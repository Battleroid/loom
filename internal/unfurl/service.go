// Package unfurl turns links into preview cards (docs/contracts.md,
// "UnfurlJSON"): it classifies a URL (YouTube, X, Instagram or any web
// page), fetches what the provider publishes through internal/netguard,
// re-hosts the images (and small videos) as unfurl_assets under
// files/unfurl/, and caches the result by URL for a week.
//
// Routes:
//
//	POST /api/unfurl {url, board, refresh?}  editor on board -> UnfurlJSON
//	GET  /api/unfurl/{id}[?board=]           viewer on a board showing it -> UnfurlJSON
//	GET  /u/{assetId}                        viewer on a board showing it -> the file
//
// "Showing it" means the board's snapshot references the unfurl (doc_refs,
// kind unfurl) or an editor unfurled the link for that board (refs only
// catch up at the next snapshot).
package unfurl

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Battleroid/loom/internal/access"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/config"
	"github.com/Battleroid/loom/internal/db"
	"github.com/Battleroid/loom/internal/ids"
	"github.com/Battleroid/loom/internal/netguard"
	"github.com/Battleroid/loom/internal/ratelimit"
	"github.com/Battleroid/loom/internal/web"
)

// Budgets.
const (
	unfurlBudget = 20 * time.Second // one whole unfurl: pages, oEmbed, every asset
	videoTimeout = 30 * time.Second // one og:video download (netguard's 5 s is for pages and images)
	maxInflight  = 4                // concurrent network unfurls, server-wide

	// Re-hosted asset caps (C3): one image or icon, and all of one
	// preview's assets together (with LOOM_MAX_UNFURL_VIDEO on top for its
	// one video). A preview re-hosts at most one video; other video slots
	// keep their poster.
	maxAssetImage = 5 << 20
	maxAssetTotal = 25 << 20
)

// Deps are the service's dependencies.
type Deps struct {
	DB     *db.DB
	Log    *slog.Logger
	Errors *web.ErrorPages
	Access *access.Resolver
	Cfg    *config.Config
	// Getter replaces the network (tests). nil: fixtures when
	// Cfg.UnfurlFixtures is set, else a netguard client.
	Getter Getter
	Now    func() time.Time
	// Limit is the per-user limiter for network fetches. nil: 30 a minute, burst 20.
	Limit *ratelimit.Limiter

	// GC (gc.go): the sidecar flush, how often the sweeper runs, how long a
	// preview stays orphaned before it is deleted, and how old it must be.
	Flusher     Flusher
	GCInterval  time.Duration // default 1 h
	OrphanGrace time.Duration // default 7 days
	MinAge      time.Duration // default 24 h
}

// Service is the unfurl feature.
type Service struct {
	d       Deps
	store   *Store
	fetcher *Fetcher
	dir     string // files/unfurl
	sem     chan struct{}

	mu     sync.Mutex
	flight map[string]*call
}

type call struct {
	done chan struct{}
	row  *Row
	err  error
}

// New builds the service.
func New(d Deps) *Service {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Limit == nil {
		d.Limit = ratelimit.New(30, time.Minute, 20)
	}
	if d.GCInterval <= 0 {
		d.GCInterval = time.Hour
	}
	if d.OrphanGrace <= 0 {
		d.OrphanGrace = 7 * 24 * time.Hour
	}
	if d.MinAge <= 0 {
		d.MinAge = 24 * time.Hour
	}
	if d.Getter == nil {
		d.Getter = NewGetter(d.Cfg, d.Log)
	}
	return &Service{
		d:       d,
		store:   &Store{db: d.DB},
		fetcher: &Fetcher{Get: d.Getter, MetaToken: d.Cfg.MetaToken, MaxVideo: d.Cfg.MaxUnfurlVideo},
		dir:     filepath.Join(d.Cfg.FilesDir, "unfurl"),
		sem:     make(chan struct{}, maxInflight),
		flight:  map[string]*call{},
	}
}

// NewGetter is the production fetcher: fixtures when LOOM_UNFURL_FIXTURES
// is set (tests), else netguard.
func NewGetter(cfg *config.Config, log *slog.Logger) Getter {
	if cfg.UnfurlFixtures == "" {
		return netguard.New(netguard.Options{})
	}
	g, err := LoadFixtures(cfg.UnfurlFixtures)
	if err != nil {
		log.Error("LOOM_UNFURL_FIXTURES: every unfurl will fail", "err", err)
		return &FixtureGetter{}
	}
	log.Warn("LOOM_UNFURL_FIXTURES is set: link previews come from test fixtures, not the network (tests only)", "dir", cfg.UnfurlFixtures)
	return g
}

// Store returns the unfurl store.
func (s *Service) Store() *Store { return s.store }

// Register adds the routes.
func (s *Service) Register(r *web.Router) {
	r.HandleFunc("POST /api/unfurl", s.create, web.SignedIn())
	r.HandleFunc("GET /api/unfurl/{id}", s.get, web.Board())
	r.HandleFunc("GET /u/{id}", s.asset, web.Board())
}

func (s *Service) serverError(w http.ResponseWriter, r *http.Request, err error) {
	s.d.Log.ErrorContext(r.Context(), "unfurl", "route", r.Pattern, "err", err)
	s.d.Errors.Error(w, r, http.StatusInternalServerError, "Something went wrong.")
}

// create handles POST /api/unfurl {"url","board","refresh"}.
func (s *Service) create(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	var in struct {
		URL     string `json:"url"`
		Board   string `json:"board"`
		Refresh bool   `json:"refresh"`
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
	role, err := s.d.Access.Resolve(r.Context(), p, nil, in.Board)
	switch {
	case errors.Is(err, access.ErrNotFound):
		s.d.Errors.NotFound(w, r)
		return
	case err != nil:
		s.serverError(w, r, err)
		return
	case !role.AtLeast(access.Editor):
		s.d.Errors.Error(w, r, http.StatusForbidden, "Only editors can add links to this board.")
		return
	}
	t, err := Classify(in.URL)
	if err != nil {
		s.d.Errors.Error(w, r, http.StatusUnprocessableEntity, "That isn't a web link loom can preview.")
		return
	}
	row, err := s.unfurlFor(r.Context(), t, p.UserID, in.Board, in.Refresh)
	if errors.Is(err, ErrLimited) {
		s.d.Errors.Error(w, r, http.StatusTooManyRequests, "Too many link previews at once. Try again in a minute.")
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	web.JSON(w, http.StatusOK, row.Data)
}

// unfurlFor unfurls t and records that board shows it. The purge's Collect
// may delete the preview between the lookup and the board link (it found
// no board showing it), and another writer may store a preview for the
// same URL first; both surface as errRaced from the store's transaction,
// and the lookup starts over, finding the other preview or fetching anew.
func (s *Service) unfurlFor(ctx context.Context, t Target, userID, board string, force bool) (*Row, error) {
	const attempts = 3
	var err error
	for range attempts {
		var row *Row
		row, err = s.unfurl(ctx, t, userID, board, force)
		if errors.Is(err, errRaced) {
			continue
		}
		if err != nil {
			return nil, err
		}
		err = s.store.AddBoard(ctx, row.ID, board, userID, s.d.Now())
		if errors.Is(err, errRaced) {
			continue
		}
		if err != nil {
			return nil, err
		}
		return row, nil
	}
	return nil, err
}

// ErrLimited means the user started too many network unfurls.
var ErrLimited = errors.New("unfurl: rate limited")

// Unfurl returns the preview for t: the cached one while it is fresh,
// else a new fetch. A failed fetch still stores (and returns) a minimal
// card, so the link node has an id to point at; a failed refresh keeps
// the last good preview.
func (s *Service) Unfurl(ctx context.Context, t Target, userID string, force bool) (*Row, error) {
	return s.unfurl(ctx, t, userID, "", force)
}

// unfurl is Unfurl on behalf of board ("" for none): a fetch re-hosts no
// more assets than fit the board's LOOM_MAX_BOARD_BYTES (C3).
func (s *Service) unfurl(ctx context.Context, t Target, userID, board string, force bool) (*Row, error) {
	prev, err := s.store.ByKey(ctx, t.Key)
	if err != nil {
		return nil, err
	}
	now := s.d.Now()
	if prev != nil && !force && now.Before(prev.ExpiresAt) {
		return prev, nil
	}
	if ok, _ := s.d.Limit.Allow("unfurl:" + userID); !ok {
		if prev != nil && !force {
			return prev, nil // stale beats nothing
		}
		return nil, ErrLimited
	}
	s.mu.Lock()
	if c, ok := s.flight[t.Key]; ok {
		s.mu.Unlock()
		select {
		case <-c.done:
			return c.row, c.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	c := &call{done: make(chan struct{})}
	s.flight[t.Key] = c
	s.mu.Unlock()

	// The fetch outlives a client that goes away, so the next request
	// finds it cached.
	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), unfurlBudget)
	c.row, c.err = s.fetchAndStore(fctx, t, prev, userID, board)
	cancel()
	s.mu.Lock()
	delete(s.flight, t.Key)
	s.mu.Unlock()
	close(c.done)
	return c.row, c.err
}

func (s *Service) fetchAndStore(ctx context.Context, t Target, prev *Row, userID, board string) (*Row, error) {
	select {
	case s.sem <- struct{}{}:
		defer func() { <-s.sem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	d := s.fetcher.Fetch(ctx, t)
	now := s.d.Now()
	if !d.OK && prev != nil && prev.Status == StatusOK {
		s.d.Log.InfoContext(ctx, "unfurl refresh failed; keeping the last preview", "provider", t.Provider, "trace", strings.Join(d.Trace, "; "))
		prev.ExpiresAt = now.Add(FailedTTL)
		return prev, s.store.SetExpiry(ctx, prev.ID, prev.ExpiresAt)
	}
	row := &Row{Key: t.Key, Status: StatusOK, FetchedAt: now, ExpiresAt: now.Add(TTL)}
	if !d.OK {
		row.Status, row.ExpiresAt = StatusFailed, now.Add(FailedTTL)
		s.d.Log.InfoContext(ctx, "unfurl failed; storing a plain card", "provider", t.Provider, "trace", strings.Join(d.Trace, "; "))
	}
	var old []Asset
	if prev != nil {
		row.ID = prev.ID
		var err error
		if old, err = s.store.Assets(ctx, prev.ID); err != nil {
			return nil, err
		}
	} else {
		row.ID = ids.New()
	}
	budget := int64(maxAssetTotal) + s.d.Cfg.MaxUnfurlVideo
	if board != "" && s.d.Cfg.MaxBoardBytes > 0 {
		used, err := boardBytes(ctx, s.d.DB.R, board)
		if err != nil {
			return nil, err
		}
		// What the board already counts of this preview is replaced, not added.
		for _, a := range old {
			used -= a.Size
		}
		budget = max(0, min(budget, s.d.Cfg.MaxBoardBytes-used))
	}
	data, keep := s.host(ctx, row.ID, d, old, budget)
	data.ID = row.ID
	row.Data = data
	dropped, err := s.store.Save(ctx, row, prev != nil, t.URL, t.Provider, userID, keep, now)
	if err != nil {
		for _, a := range keep {
			if !containsAsset(old, a.ID) {
				_ = os.Remove(s.path(a.ID))
			}
		}
		return nil, err
	}
	for _, a := range dropped {
		_ = os.Remove(s.path(a.ID))
	}
	return row, nil
}

func containsAsset(as []Asset, id string) bool {
	for _, a := range as {
		if a.ID == id {
			return true
		}
	}
	return false
}

func (s *Service) path(assetID string) string {
	return filepath.Join(s.dir, assetID[:2], assetID)
}

// AssetURL is where an asset is served.
func AssetURL(id string) string { return "/u/" + id }

// host downloads the draft's media, thumb and icon, stores the files, and
// returns the UnfurlJSON pointing at them plus every asset it uses. Assets
// of the previous version with the same bytes are reused (same id).
func (s *Service) host(ctx context.Context, unfurlID string, d *Draft, old []Asset, budget int64) (Unfurl, []Asset) {
	out := d.Unfurl
	out.Media = []Media{}
	out.Thumb, out.Icon = "", ""
	h := &hoster{s: s, ctx: ctx, unfurlID: unfurlID, old: old, d: d, budget: budget, imageBudget: min(budget, maxAssetTotal)}
	videoSlot := -1 // the one media slot that may re-host a video
	for i, m := range d.Media {
		if m.Kind == "video" && m.URL != "" {
			videoSlot = i
			break
		}
	}

	type slot struct {
		m      Media
		main   *Asset
		poster *Asset
	}
	slots := make([]slot, len(d.Media))
	var wg sync.WaitGroup
	for i, m := range d.Media {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sl := slot{m: m}
			if m.Kind == "video" {
				if i == videoSlot {
					sl.main = h.fetch(m.URL, m.Alt, "video")
				}
				if m.Poster != "" {
					sl.poster = h.fetch(m.Poster, nil, "image")
				}
			} else {
				sl.main = h.fetch(m.URL, m.Alt, "image")
			}
			slots[i] = sl
		}()
	}
	var icon *Asset
	if d.Icon != "" {
		wg.Add(1)
		go func() { defer wg.Done(); icon = h.fetch(d.Icon, nil, "icon") }()
	}
	wg.Wait()

	for _, sl := range slots {
		switch {
		case sl.m.Kind == "video" && sl.main != nil:
			m := Media{Kind: "video", URL: AssetURL(sl.main.ID), W: sl.m.W, H: sl.m.H}
			if sl.poster != nil {
				m.Poster = AssetURL(sl.poster.ID)
				if m.W == 0 || m.H == 0 {
					m.W, m.H = sl.poster.W, sl.poster.H
				}
			}
			out.Media = append(out.Media, m)
		case sl.m.Kind == "video" && sl.poster != nil:
			// Not re-hosted (too large, not mp4/webm, or not the one video a
			// preview keeps): the poster only, still a video, so the card plays
			// it through the provider's live embed.
			w, hh := sl.m.W, sl.m.H
			if w == 0 || hh == 0 {
				w, hh = sl.poster.W, sl.poster.H
			}
			out.Media = append(out.Media, Media{Kind: "video", URL: "", Poster: AssetURL(sl.poster.ID), W: w, H: hh})
		case sl.main != nil:
			w, hh := sl.main.W, sl.main.H
			if w == 0 || hh == 0 {
				w, hh = sl.m.W, sl.m.H
			}
			out.Media = append(out.Media, Media{Kind: "image", URL: AssetURL(sl.main.ID), W: w, H: hh})
		}
	}
	// The same bytes under two URLs are one picture.
	uniq := out.Media[:0]
	seen := map[string]bool{}
	for _, m := range out.Media {
		k := m.URL
		if k == "" {
			k = "poster:" + m.Poster
		}
		if !seen[k] {
			seen[k] = true
			uniq = append(uniq, m)
		}
	}
	out.Media = uniq
	for _, m := range out.Media {
		if m.Kind == "image" {
			out.Thumb = m.URL
			break
		}
		if m.Poster != "" {
			out.Thumb = m.Poster
			break
		}
	}
	if icon != nil {
		out.Icon = AssetURL(icon.ID)
	}
	return out, h.used()
}

type hoster struct {
	s        *Service
	ctx      context.Context
	unfurlID string
	old      []Asset
	d        *Draft

	// budget is what all new assets may take together; images and icons
	// share imageBudget within it.
	budget, imageBudget int64
	spent, imageSpent   int64 // under mu

	mu   sync.Mutex
	keep []Asset
}

func (h *hoster) trace(format string, a ...any) {
	h.mu.Lock()
	h.d.tracef(format, a...)
	h.mu.Unlock()
}

func (h *hoster) used() []Asset {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.keep
}

// fetch downloads u (then each alt until one works), checks its type and
// stores it. nil when nothing usable came back.
func (h *hoster) fetch(u string, alts []string, kind string) *Asset {
	for _, src := range append([]string{u}, alts...) {
		if a := h.one(src, kind); a != nil {
			return a
		}
	}
	return nil
}

func (h *hoster) one(src, kind string) *Asset {
	h.mu.Lock()
	left := h.budget - h.spent
	h.mu.Unlock()
	if left <= 0 {
		h.trace("%s %s: skipped, the board's storage is full", kind, shortURL(src))
		return nil
	}
	req := netguard.Request{URL: src, Accept: "image/avif,image/webp,image/png,image/jpeg,image/*;q=0.8", Max: maxAssetImage}
	if kind == "video" {
		req = netguard.Request{URL: src, Accept: "video/mp4,video/webm;q=0.9", Max: h.s.d.Cfg.MaxUnfurlVideo, Timeout: videoTimeout}
	}
	res, err := h.s.fetcher.Get.Get(h.ctx, req)
	if err != nil {
		h.trace("%s %s: %s", kind, shortURL(src), errText(err))
		return nil
	}
	var mime string
	if kind == "video" {
		mime = sniffVideo(res.Body)
	} else {
		mime = sniffImage(res.Body, kind == "icon")
	}
	if mime == "" {
		h.trace("%s %s: not a usable type (%s)", kind, shortURL(src), http.DetectContentType(res.Body))
		return nil
	}
	sum := sha256.Sum256(res.Body)
	sha := hex.EncodeToString(sum[:])
	h.mu.Lock()
	for _, a := range h.keep {
		if a.SHA256 == sha && a.Kind == kind {
			h.mu.Unlock()
			return &a
		}
	}
	if !h.reserve(kind, int64(len(res.Body))) {
		h.mu.Unlock()
		h.trace("%s %s: %d bytes, over the preview's or the board's storage budget", kind, shortURL(src), len(res.Body))
		return nil
	}
	for _, a := range h.old {
		if a.SHA256 == sha && a.Kind == kind {
			h.keep = append(h.keep, a)
			h.mu.Unlock()
			return &a
		}
	}
	h.mu.Unlock()
	a := Asset{ID: ids.New(), UnfurlID: h.unfurlID, Kind: kind, Mime: mime, Size: int64(len(res.Body)), SHA256: sha, Source: src}
	if kind != "video" {
		a.W, a.H = imageSize(res.Body, mime)
	}
	if err := h.s.writeFile(a.ID, res.Body); err != nil {
		h.trace("%s %s: store: %s", kind, shortURL(src), errText(err))
		return nil
	}
	h.trace("%s %s: %s, %d bytes, %dx%d", kind, shortURL(src), mime, a.Size, a.W, a.H)
	h.mu.Lock()
	h.keep = append(h.keep, a)
	h.mu.Unlock()
	return &a
}

func shortURL(s string) string {
	if i := strings.IndexByte(s, '?'); i >= 0 {
		s = s[:i] + "?…"
	}
	return capRunes(s, 120)
}

func (s *Service) writeFile(id string, b []byte) error {
	dir := filepath.Dir(s.path(id))
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, werr := f.Write(b)
	cerr := f.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, s.path(id)); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// ---- reading -------------------------------------------------------------------

// canView reports whether the caller may see unfurl id: a viewer or above on
// a board that shows it, by access.ResolveRequest (the session, or a
// view-link grant from the loom_view cookie for that board, as /m/* does).
// hint narrows the check to one board (the board the canvas is on). The
// owner of a library item holding the preview may see it too (no hint).
func (s *Service) canView(ctx context.Context, r *http.Request, id, hint string) (bool, error) {
	if !hasCaller(r) {
		return false, nil
	}
	// The owner of a library item that holds it (library.go), even before
	// any board shows it.
	if p := auth.FromContext(ctx); p != nil && hint == "" {
		if ok, err := s.libraryOwns(ctx, p.UserID, id); err != nil || ok {
			return ok, err
		}
	}
	var boards []string
	if hint != "" {
		ok, err := s.store.BoardShows(ctx, id, hint)
		if err != nil || !ok {
			return false, err
		}
		boards = []string{hint}
	} else {
		var err error
		if boards, err = s.store.Boards(ctx, id); err != nil {
			return false, err
		}
	}
	for _, b := range boards {
		role, _, err := s.d.Access.ResolveRequest(r, b)
		if errors.Is(err, access.ErrNotFound) {
			continue
		}
		if err != nil {
			return false, err
		}
		if role.AtLeast(access.Viewer) {
			return true, nil
		}
	}
	return false, nil
}

// hasCaller reports whether the request carries a session or a view
// cookie; with neither there is nothing to resolve.
func hasCaller(r *http.Request) bool {
	if auth.FromContext(r.Context()) != nil {
		return true
	}
	c, err := r.Cookie(access.ViewCookieName)
	return err == nil && c.Value != ""
}

func (s *Service) denied(w http.ResponseWriter, r *http.Request) {
	if !hasCaller(r) {
		s.d.Errors.Unauthenticated(w, r)
		return
	}
	s.d.Errors.Error(w, r, http.StatusNotFound, "No such link preview.")
}

// get handles GET /api/unfurl/{id}?board=.
func (s *Service) get(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !ids.Valid(id) {
		s.denied(w, r)
		return
	}
	ok, err := s.canView(r.Context(), r, id, r.URL.Query().Get("board"))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if !ok {
		s.denied(w, r)
		return
	}
	row, err := s.store.ByID(r.Context(), id)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if row == nil {
		s.denied(w, r)
		return
	}
	w.Header().Set("Cache-Control", "private, no-cache")
	web.JSON(w, http.StatusOK, row.Data)
}

// asset handles GET /u/{id}: a re-hosted image or video, with Range. Every
// refusal is a plain 404, signed in or not: an <img> has no use for a
// sign-in redirect.
func (s *Service) asset(w http.ResponseWriter, r *http.Request) {
	notFound := func() { s.d.Errors.Error(w, r, http.StatusNotFound, "No such file.") }
	id := r.PathValue("id")
	if !ids.Valid(id) {
		notFound()
		return
	}
	a, err := s.store.Asset(r.Context(), id)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if a == nil {
		notFound()
		return
	}
	ok, err := s.canView(r.Context(), r, a.UnfurlID, r.URL.Query().Get("board"))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if !ok {
		notFound()
		return
	}
	f, err := os.Open(s.path(a.ID))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			notFound()
			return
		}
		s.serverError(w, r, err)
		return
	}
	defer func() { _ = f.Close() }()
	h := w.Header()
	web.SetRawHeaders(h)
	h.Set("Content-Type", a.Mime)
	h.Set("Cache-Control", "private, max-age=86400")
	// Fetches and imports both hash the bytes, so the sha is always 64 hex;
	// an older imported row may still carry a short one (O6).
	etag := a.ID
	if len(a.SHA256) >= 32 {
		etag = a.SHA256[:32]
	}
	h.Set("ETag", fmt.Sprintf(`"%s"`, etag))
	http.ServeContent(w, r, "", a.Created, f)
}

// Collect deletes those of ids that no board shows any more, with their
// re-hosted files. The purge of a deleted board calls it with the unfurls
// that board showed; a preview another board still uses stays. It returns
// how many previews went.
func (s *Service) Collect(ctx context.Context, ids []string) (int, error) {
	n := 0
	for _, id := range ids {
		assets, deleted, err := s.store.deleteUnreferenced(ctx, id)
		if err != nil {
			return n, err
		}
		if deleted {
			n++
		}
		for _, a := range assets {
			if err := os.Remove(s.path(a)); err != nil && !errors.Is(err, os.ErrNotExist) {
				s.d.Log.WarnContext(ctx, "unfurl collect: remove asset", "err", err)
			}
		}
	}
	return n, nil
}

// BoardUnfurls lists the unfurls board shows (for the purge).
func (s *Service) BoardUnfurls(ctx context.Context, board string) ([]string, error) {
	return s.store.BoardUnfurls(ctx, board)
}

// reserve takes n bytes of an asset of kind from the budgets, or reports
// that they don't fit. The caller holds mu.
func (h *hoster) reserve(kind string, n int64) bool {
	if h.spent+n > h.budget || (kind != "video" && h.imageSpent+n > h.imageBudget) {
		return false
	}
	h.spent += n
	if kind != "video" {
		h.imageSpent += n
	}
	return true
}
