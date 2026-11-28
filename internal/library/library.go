// Package library is each user's personal media library (docs/library.md,
// docs/contracts.md "Library"): links, files and notes saved for later and
// placed on any board the user edits.
//
//	POST   /api/library/items {"url"} | {"node","fromBoard"}  session or library:write key (node: session only)
//	GET    /api/library/items?cursor=&q=&kind=&unused=&limit= session or library:read key
//	DELETE /api/library/items/{id}                           session
//	POST   /api/library/items/{id}/place {"board"}           session, editor on board -> NodeJSON
//	GET    /library/m/{id}, /library/m/{id}/thumb            the item's owner (everyone else: plain 404)
//	GET    /library                                          session: the library page
//
// Items are a full copy, made at once: a link is unfurled into a private
// preview the item owns (internal/unfurl, library.go), a board node's file
// becomes the item's own reference to the stored blob (internal/media,
// library.go). Both count toward the user's LOOM_MAX_LIBRARY_BYTES and live
// until the item is deleted. Another user, or a guest, gets 404 for
// anything of someone else's.
package library

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/Battleroid/loom/internal/access"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/db"
	"github.com/Battleroid/loom/internal/ids"
	"github.com/Battleroid/loom/internal/media"
	"github.com/Battleroid/loom/internal/unfurl"
	"github.com/Battleroid/loom/internal/web"
)

// Deps are the service's dependencies.
type Deps struct {
	DB       *db.DB
	Log      *slog.Logger
	Errors   *web.ErrorPages
	Render   *web.Renderer
	Access   *access.Resolver
	Media    *media.Service
	Unfurl   *unfurl.Service
	MaxBytes int64 // LOOM_MAX_LIBRARY_BYTES
	Now      func() time.Time
}

// Service is the library feature.
type Service struct {
	d     Deps
	store *store
}

// New builds the service.
func New(d Deps) *Service {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.MaxBytes <= 0 {
		d.MaxBytes = 2 << 30
	}
	return &Service{d: d, store: &store{db: d.DB}}
}

// Register adds the routes.
func (s *Service) Register(r *web.Router) {
	r.HandleFunc("POST /api/library/items", s.create, web.SignedIn(), web.Scope(auth.ScopeLibraryWrite))
	r.HandleFunc("GET /api/library/items", s.list, web.SignedIn(), web.Scope(auth.ScopeLibraryRead))
	r.HandleFunc("DELETE /api/library/items/{id}", s.remove, web.SignedIn())
	r.HandleFunc("POST /api/library/items/{id}/place", s.place, web.SignedIn())
	// Board(): these load in <img>, so every refusal, signed in or not, is
	// the plain 404 the handler answers (as for /m/), never a sign-in.
	r.HandleFunc("GET /library/m/{id}", s.file(false), web.Board())
	r.HandleFunc("GET /library/m/{id}/thumb", s.file(true), web.Board())
	r.HandleFunc("GET /library", s.page, web.SignedIn())
}

func (s *Service) serverError(w http.ResponseWriter, r *http.Request, err error) {
	s.d.Log.ErrorContext(r.Context(), "library", "route", r.Pattern, "err", err)
	s.d.Errors.Error(w, r, http.StatusInternalServerError, "Something went wrong.")
}

func (s *Service) notFound(w http.ResponseWriter, r *http.Request) {
	s.d.Errors.Error(w, r, http.StatusNotFound, "No such library item.")
}

func (s *Service) full(w http.ResponseWriter, r *http.Request) {
	s.d.Errors.Error(w, r, http.StatusRequestEntityTooLarge, "Your library is full: it would pass "+humanSize(s.d.MaxBytes)+".")
}

// ---- create -------------------------------------------------------------------

type createIn struct {
	URL       string          `json:"url"`
	Node      json.RawMessage `json:"node"`
	FromBoard string          `json:"fromBoard"`
}

// create handles POST /api/library/items.
func (s *Service) create(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	var in createIn
	if err := web.DecodeJSON(r, &in); err != nil {
		var ae *web.APIError
		if errors.As(err, &ae) {
			s.d.Errors.Error(w, r, ae.Status, ae.Msg)
			return
		}
		s.serverError(w, r, err)
		return
	}
	switch {
	case len(in.Node) > 0 && string(in.Node) != "null":
		if p.ViaKey() {
			s.d.Errors.Error(w, r, http.StatusForbidden, "API keys can only save links.")
			return
		}
		s.createFromNode(w, r, p, in)
	case in.URL != "":
		s.createFromURL(w, r, p, in.URL)
	default:
		s.d.Errors.Error(w, r, http.StatusBadRequest, `Send {"url"} or {"node","fromBoard"}.`)
	}
}

// answer writes a create's result: 201 for a new item, 200 for the one
// the library already had.
func (s *Service) answer(w http.ResponseWriter, r *http.Request, it *Item, isNew bool) {
	status := http.StatusOK
	if isNew {
		status = http.StatusCreated
	}
	web.JSON(w, status, it.JSON())
}

func (s *Service) createFromURL(w http.ResponseWriter, r *http.Request, p *auth.Principal, raw string) {
	t, err := unfurl.Classify(raw)
	if err != nil {
		s.d.Errors.Error(w, r, http.StatusUnprocessableEntity, "That isn't a web link loom can preview.")
		return
	}
	node := Node{"type": "link", "w": 0.0, "h": 0.0, "rot": 0.0, "locked": false, "style": map[string]any{}, "data": map[string]any{"url": t.URL}}
	s.saveLink(w, r, p, t, node, "", t.Provider)
}

// saveLink makes a link item for t (or answers the one the user has): a
// private copy of preview fromUnfurl when given (a board's), else a fresh
// fetch. The quota is checked before the fetch (the space left caps what it
// re-hosts) and again with the result.
func (s *Service) saveLink(w http.ResponseWriter, r *http.Request, p *auth.Principal, t unfurl.Target, node Node, fromUnfurl, source string) {
	ctx := r.Context()
	key := unfurl.URLKey(t)
	if it, err := s.store.byKey(ctx, p.UserID, key); err != nil {
		s.serverError(w, r, err)
		return
	} else if it != nil {
		s.answer(w, r, it, false)
		return
	}
	n, err := used(ctx, s.d.DB.R, p.UserID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	left := s.d.MaxBytes - n
	if left <= 0 {
		s.full(w, r)
		return
	}
	var row *unfurl.Row
	if fromUnfurl != "" {
		row, err = s.d.Unfurl.ClonePrivate(ctx, fromUnfurl, p.UserID, left)
	}
	if row == nil && err == nil {
		row, err = s.d.Unfurl.FetchPrivate(ctx, t, p.UserID, left)
	}
	switch {
	case errors.Is(err, unfurl.ErrNoRoom):
		s.full(w, r)
		return
	case errors.Is(err, unfurl.ErrLimited):
		w.Header().Set("Retry-After", "60")
		s.d.Errors.Error(w, r, http.StatusTooManyRequests, "Too many link previews at once. Try again in a minute.")
		return
	case err != nil:
		s.serverError(w, r, err)
		return
	}
	d := node.data()
	d["url"] = t.URL
	d["unfurlId"] = row.ID
	delete(d, "show") // placing takes the board's or the person's default
	title := row.Data.Title
	if title == "" {
		title = t.URL
	}
	summary := row.Data.Text
	if summary == "" {
		summary = row.Data.Description
	}
	it := &Item{ID: ids.New(), UserID: p.UserID, Kind: "link", Source: source, Title: capRunes(title, 300), Summary: capRunes(summary, 280), Thumb: row.Data.Thumb,
		URL: t.URL, URLKey: key, Node: node, UnfurlID: row.ID}
	err = s.store.insert(ctx, it, nil, s.d.MaxBytes, s.d.Now())
	if err != nil {
		// The private preview has no other user: collect it at once.
		if _, cerr := s.d.Unfurl.Collect(context.WithoutCancel(ctx), []string{row.ID}); cerr != nil {
			s.d.Log.WarnContext(ctx, "library: drop unused preview", "err", cerr)
		}
	}
	switch {
	case errors.Is(err, errDuplicate):
		// Another request for the same URL won the race.
		won, gerr := s.store.byKey(ctx, p.UserID, key)
		if gerr != nil || won == nil {
			s.serverError(w, r, errors.Join(err, gerr))
			return
		}
		s.answer(w, r, won, false)
	case errors.Is(err, errFull):
		s.full(w, r)
	case err != nil:
		s.serverError(w, r, err)
	default:
		got, gerr := s.store.get(ctx, p.UserID, it.ID)
		if gerr != nil || got == nil {
			s.serverError(w, r, errors.Join(gerr, errors.New("library: item vanished")))
			return
		}
		s.answer(w, r, got, true)
	}
}

// createFromNode copies a node of fromBoard (viewer or above) and its media
// into the library.
func (s *Service) createFromNode(w http.ResponseWriter, r *http.Request, p *auth.Principal, in createIn) {
	ctx := r.Context()
	role, err := s.d.Access.Resolve(ctx, p, nil, in.FromBoard)
	if errors.Is(err, access.ErrNotFound) || (err == nil && !role.AtLeast(access.Viewer)) {
		s.d.Errors.Error(w, r, http.StatusNotFound, "No such board.")
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	node, ok := parseNode(in.Node)
	if !ok {
		s.d.Errors.Error(w, r, http.StatusBadRequest, "That isn't a board node.")
		return
	}
	switch node.typ() {
	case "note":
		it := &Item{ID: ids.New(), UserID: p.UserID, Kind: "note", Source: "board", Title: noteTitle(node.str("text")), Node: node}
		s.finishInsert(w, r, it, nil)
	case "link":
		t, err := unfurl.Classify(node.dataStr("url"))
		if err != nil {
			s.d.Errors.Error(w, r, http.StatusUnprocessableEntity, "That isn't a web link loom can preview.")
			return
		}
		from := node.dataStr("unfurlId")
		if from != "" {
			shows, err := s.d.Unfurl.Store().BoardShows(ctx, from, in.FromBoard)
			if err != nil {
				s.serverError(w, r, err)
				return
			}
			if !shows {
				from = "" // not this board's: fetch the link afresh rather than copy another board's preview
			}
		}
		s.saveLink(w, r, p, t, node, from, "board")
	default:
		s.saveMedia(w, r, p, node, in.FromBoard)
	}
}

// saveMedia takes a reference to the node's file, which must be a media row
// of fromBoard.
func (s *Service) saveMedia(w http.ResponseWriter, r *http.Request, p *auth.Principal, node Node, fromBoard string) {
	ctx := r.Context()
	m, err := s.d.Media.Lookup(ctx, node.dataStr("mediaId"))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if m == nil || m.BoardID != fromBoard {
		s.d.Errors.Error(w, r, http.StatusNotFound, "That file is not on this board.")
		return
	}
	lm := &libMedia{ID: ids.New(), SHA: m.SHA, Kind: m.Kind, Mime: m.Mime, Size: m.Size, W: m.W, H: m.H, Name: m.Name, ThumbMime: m.ThumbMime}
	node["type"] = m.Kind
	node.data()["mediaId"] = lm.ID
	title := node.dataStr("name")
	if title == "" {
		title = m.Name
	}
	it := &Item{ID: ids.New(), UserID: p.UserID, Kind: m.Kind, Source: "board", Title: capRunes(title, 300), Node: node}
	if m.Kind == media.KindImage {
		it.Thumb = "/library/m/" + lm.ID + "/thumb"
	}
	s.finishInsert(w, r, it, lm)
}

// finishInsert inserts a non-link item (and its file, under the media blob
// lock) and answers 201.
func (s *Service) finishInsert(w http.ResponseWriter, r *http.Request, it *Item, lm *libMedia) {
	ctx := r.Context()
	if lm != nil {
		n, err := used(ctx, s.d.DB.R, it.UserID)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		if n+lm.Size > s.d.MaxBytes {
			s.full(w, r)
			return
		}
	}
	insert := func() error { return s.store.insert(ctx, it, lm, s.d.MaxBytes, s.d.Now()) }
	var err error
	if lm != nil {
		err = s.d.Media.Retain(lm.SHA, insert)
	} else {
		err = insert()
	}
	switch {
	case errors.Is(err, errFull):
		s.full(w, r)
		return
	case errors.Is(err, media.ErrBlobMissing):
		s.d.Errors.Error(w, r, http.StatusNotFound, "That file is not on this board.")
		return
	case err != nil:
		s.serverError(w, r, err)
		return
	}
	got, err := s.store.get(ctx, it.UserID, it.ID)
	if err != nil || got == nil {
		s.serverError(w, r, errors.Join(err, errors.New("library: item vanished")))
		return
	}
	s.answer(w, r, got, true)
}

// ---- list ---------------------------------------------------------------------

// list handles GET /api/library/items.
func (s *Service) list(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	f, ok := s.filter(w, r)
	if !ok {
		return
	}
	items, next, err := s.store.list(r.Context(), p.UserID, f)
	if errors.Is(err, errCursor) {
		s.d.Errors.Error(w, r, http.StatusBadRequest, "That cursor is not valid.")
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	out := struct {
		Items []ItemJSON `json:"items"`
		Next  string     `json:"next"`
	}{Items: make([]ItemJSON, 0, len(items)), Next: next}
	for _, it := range items {
		out.Items = append(out.Items, it.JSON())
	}
	web.JSON(w, http.StatusOK, out)
}

// filter reads q, kind, unused, cursor and limit.
func (s *Service) filter(w http.ResponseWriter, r *http.Request) (Filter, bool) {
	q := r.URL.Query()
	f := Filter{Q: capRunes(q.Get("q"), 200), Kind: q.Get("kind"), Unused: q.Get("unused") == "1" || q.Get("unused") == "true", Cursor: q.Get("cursor"), Limit: 50}
	if f.Kind != "" && !nodeTypes[f.Kind] {
		s.d.Errors.Error(w, r, http.StatusBadRequest, "kind is one of link, image, video, audio, file or note.")
		return f, false
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100 {
			s.d.Errors.Error(w, r, http.StatusBadRequest, "limit is a number from 1 to 100.")
			return f, false
		}
		f.Limit = n
	}
	return f, true
}

// ---- delete -------------------------------------------------------------------

// remove handles DELETE /api/library/items/{id}: the item goes, and with it
// its file and preview unless something else still uses them.
func (s *Service) remove(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p := auth.FromContext(ctx)
	id := r.PathValue("id")
	if !ids.Valid(id) {
		s.notFound(w, r)
		return
	}
	var unfurlID string
	var found bool
	err := s.d.Media.Release(ctx, func() ([]string, error) {
		shas, u, ok, err := s.store.remove(ctx, p.UserID, id)
		unfurlID, found = u, ok
		return shas, err
	})
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if !found {
		s.notFound(w, r)
		return
	}
	if unfurlID != "" {
		// Kept while a board still shows it (the usual reference rules).
		if _, err := s.d.Unfurl.Collect(context.WithoutCancel(ctx), []string{unfurlID}); err != nil {
			s.d.Log.WarnContext(ctx, "library: collect preview", "err", err)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

// ---- place --------------------------------------------------------------------

// place handles POST /api/library/items/{id}/place {"board"}: the item's
// file or preview is copied to the board and the node (without x and y)
// comes back for the canvas to insert. The item stays in the library.
func (s *Service) place(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p := auth.FromContext(ctx)
	var in struct {
		Board string `json:"board"`
	}
	if err := web.DecodeJSON(r, &in); err != nil {
		var ae *web.APIError
		if errors.As(err, &ae) {
			s.d.Errors.Error(w, r, ae.Status, ae.Msg)
			return
		}
		s.serverError(w, r, err)
		return
	}
	it, err := s.store.get(ctx, p.UserID, r.PathValue("id"))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if it == nil {
		s.notFound(w, r)
		return
	}
	role, err := s.d.Access.Resolve(ctx, p, nil, in.Board)
	switch {
	case errors.Is(err, access.ErrNotFound), err == nil && role == access.None:
		s.d.Errors.Error(w, r, http.StatusNotFound, "No such board.")
		return
	case err != nil:
		s.serverError(w, r, err)
		return
	case !role.AtLeast(access.Editor):
		s.d.Errors.Error(w, r, http.StatusForbidden, "Only the board's editors can add to it.")
		return
	}
	node := it.Node.clone()
	switch it.Kind {
	case "link":
		d := node.data()
		delete(d, "show")
		delete(d, "unfurlId")
		if it.UnfurlID != "" {
			err := s.d.Unfurl.ShowOnBoard(ctx, it.UnfurlID, in.Board, p.UserID)
			switch {
			case errors.Is(err, unfurl.ErrNoRoom):
				s.boardFull(w, r)
				return
			case errors.Is(err, unfurl.ErrGone):
			case err != nil:
				s.serverError(w, r, err)
				return
			default:
				d["unfurlId"] = it.UnfurlID
			}
		}
	case "note":
	default:
		lm, err := s.store.media(ctx, p.UserID, it.MediaID)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		if lm == nil {
			s.serverError(w, r, errors.New("library: media item without its file "+it.ID))
			return
		}
		info, err := s.d.Media.CopyToBoard(ctx, lm.media(), in.Board, p.UserID)
		switch {
		case errors.Is(err, media.ErrBoardFull):
			s.boardFull(w, r)
			return
		case err != nil:
			s.serverError(w, r, err)
			return
		}
		node.data()["mediaId"] = info.ID
	}
	node["by"] = p.UserID
	node["at"] = s.d.Now().UnixMilli()
	if err := s.store.placed(ctx, it.ID, in.Board, s.d.Now()); err != nil {
		s.serverError(w, r, err)
		return
	}
	web.JSON(w, http.StatusOK, node)
}

func (s *Service) boardFull(w http.ResponseWriter, r *http.Request) {
	s.d.Errors.Error(w, r, http.StatusRequestEntityTooLarge, "This board is full: it has no room for the item's files.")
}

// ---- files --------------------------------------------------------------------

// file serves an item's file (or its thumbnail) to its owner. Everyone
// else gets a plain 404, as for /m/.
func (s *Service) file(thumb bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var lm *libMedia
		if p := auth.FromContext(r.Context()); p != nil && !p.ViaKey() {
			var err error
			if lm, err = s.store.media(r.Context(), p.UserID, r.PathValue("id")); err != nil {
				s.serverError(w, r, err)
				return
			}
		}
		if lm == nil {
			w.Header().Set("Cache-Control", "no-store")
			http.Error(w, "Not found.", http.StatusNotFound)
			return
		}
		m := lm.media()
		s.d.Media.Serve(w, r, &m, thumb)
	}
}

func humanSize(n int64) string {
	units := []string{"bytes", "KiB", "MiB", "GiB", "TiB"}
	f := float64(n)
	i := 0
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	return strconv.FormatFloat(float64(int64(f*10+0.5))/10, 'f', -1, 64) + " " + units[i]
}
