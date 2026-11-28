package library

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/Battleroid/loom/internal/access"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/web"
)

// pageItem is one row of the library page.
type pageItem struct {
	*Item
	Text     string
	Href     string // where the title goes: the link, or the file; "" for a note
	External bool
	Ext      string // a file's extension, for the type tile
	Meta     []string
}

// pageKind is one option of the kind filter.
type pageKind struct{ Value, Label string }

var pageKinds = []pageKind{{"", "All"}, {"link", "Links"}, {"image", "Images"}, {"video", "Video"}, {"audio", "Audio"}, {"file", "Files"}, {"note", "Notes"}}

// page handles GET /library.
func (s *Service) page(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p := auth.FromContext(ctx)
	q := r.URL.Query()
	f := Filter{Q: capRunes(strings.TrimSpace(q.Get("q")), 200), Kind: q.Get("kind"), Unused: q.Get("unused") == "1", Cursor: q.Get("cursor"), Limit: 40}
	if !nodeTypes[f.Kind] {
		f.Kind = ""
	}
	items, next, err := s.store.list(ctx, p.UserID, f)
	if errors.Is(err, errCursor) {
		f.Cursor = ""
		items, next, err = s.store.list(ctx, p.UserID, f)
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	n, err := used(ctx, s.d.DB.R, p.UserID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	boards, err := s.editableBoards(r, p)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	rows := make([]pageItem, 0, len(items))
	for _, it := range items {
		rows = append(rows, s.pageItem(it))
	}
	var nextURL, firstURL string
	if next != "" {
		v := url.Values{}
		if f.Q != "" {
			v.Set("q", f.Q)
		}
		if f.Kind != "" {
			v.Set("kind", f.Kind)
		}
		if f.Unused {
			v.Set("unused", "1")
		}
		first := v.Encode()
		v.Set("cursor", next)
		nextURL = "/library?" + v.Encode()
		firstURL = "/library?" + first
	} else if f.Cursor != "" {
		v := url.Values{}
		if f.Q != "" {
			v.Set("q", f.Q)
		}
		if f.Kind != "" {
			v.Set("kind", f.Kind)
		}
		if f.Unused {
			v.Set("unused", "1")
		}
		firstURL = "/library?" + v.Encode()
	}
	pct := 0.0
	if s.d.MaxBytes > 0 {
		pct = float64(n) / float64(s.d.MaxBytes) * 100
	}
	s.d.Render.Page(w, r, http.StatusOK, "library/library", web.Page{
		Title: "Library", Scripts: []string{"js/library.js"}, Styles: []string{"css/library.css"},
		Data: map[string]any{
			"Items":    rows,
			"Filter":   f,
			"Kinds":    pageKinds,
			"Next":     nextURL,
			"First":    firstURL,
			"Paged":    f.Cursor != "",
			"Filtered": f.Q != "" || f.Kind != "" || f.Unused,
			"Used":     humanSize(n),
			"Max":      humanSize(s.d.MaxBytes),
			"Pct":      strconv.FormatFloat(min(pct, 100), 'f', 1, 64) + "%",
			"PctWord":  strconv.Itoa(int(pct+0.5)) + "%",
			"Warn":     pct >= 80,
			"Boards":   boards,
		},
	})
}

func (s *Service) pageItem(it *Item) pageItem {
	pi := pageItem{Item: it, Text: it.JSON().Text}
	if strings.TrimSpace(pi.Text) == it.Title {
		pi.Text = "" // a one-line note says it in its title
	}
	switch it.Kind {
	case "link":
		pi.Href, pi.External = it.URL, true
		pi.Meta = append(pi.Meta, sourceWord(it.Source, it.URL))
	case "note":
		pi.Meta = append(pi.Meta, "note")
	default:
		pi.Href = "/library/m/" + it.MediaID
		pi.Ext = ext(it.Title)
		kind := it.Kind
		if it.Mime != "" {
			kind = shortMime(it.Mime)
		}
		if it.W > 0 && it.H > 0 {
			kind += " · " + strconv.Itoa(it.W) + "×" + strconv.Itoa(it.H)
		}
		pi.Meta = append(pi.Meta, kind, humanSize(it.Size))
	}
	pi.Meta = append(pi.Meta, "added "+it.CreatedAt.UTC().Format("Jan 2"))
	return pi
}

func sourceWord(source, raw string) string {
	switch source {
	case "x":
		return "X post"
	case "instagram":
		return "Instagram post"
	case "youtube":
		return "YouTube video"
	}
	if u, err := url.Parse(raw); err == nil && u.Hostname() != "" {
		return strings.TrimPrefix(u.Hostname(), "www.")
	}
	return "link"
}

func shortMime(m string) string {
	if _, sub, ok := strings.Cut(m, "/"); ok {
		sub = strings.TrimPrefix(sub, "x-")
		if i := strings.IndexAny(sub, "+;"); i > 0 {
			sub = sub[:i]
		}
		return sub
	}
	return m
}

func ext(name string) string {
	if i := strings.LastIndexByte(name, '.'); i > 0 && len(name)-i <= 8 {
		return strings.ToLower(name[i+1:])
	}
	return "file"
}

// editableBoards lists the boards the user may place items on, for the
// board picker.
func (s *Service) editableBoards(r *http.Request, p *auth.Principal) ([]Board, error) {
	cands, err := s.store.candidateBoards(r.Context(), p.UserID, p.IsAdmin())
	if err != nil {
		return nil, err
	}
	out := cands[:0]
	for _, b := range cands {
		role, err := s.d.Access.Resolve(r.Context(), p, nil, b.ID)
		if errors.Is(err, access.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if role.AtLeast(access.Editor) {
			out = append(out, b)
		}
	}
	return out, nil
}
