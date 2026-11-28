package web

import (
	"bytes"
	"embed"
	"fmt"
	"github.com/Battleroid/loom/internal/version"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Battleroid/loom/internal/auth"
)

//go:embed all:templates
var templateFS embed.FS

// Page is what a handler passes to Renderer.Page.
type Page struct {
	Title      string   // <title> prefix; empty shows only the site name
	Scripts    []string // extra ES modules under /static/, e.g. "canvas/canvas.js"
	Styles     []string // extra stylesheets under /static/
	NoReferrer bool     // send no referrer from this page (it carries a token)
	Data       any
}

// Site is per-request data every template can use as .Site.
type Site struct {
	Name            string // "loom"
	Host            string // the public host
	OIDCEnabled     bool
	OIDCName        string
	PasswordLogin   bool
	UserAvatar      string // the signed-in user's avatar URL at 64 px (header menu), "" for none
	UserAvatarLarge string // the same at 256 px (Settings' photo field), "" for none
}

type view struct {
	Page
	P      *auth.Principal
	Site   Site
	Path   string
	Layout string
}

// The page frames in templates/_layout.
const (
	LayoutApp   = "app"   // signed-in pages: a quiet top bar and a centred column
	LayoutAuth  = "auth"  // sign-in, setup and error results: one centred card
	LayoutBoard = "board" // the board: its own chrome bar and a full-viewport canvas
)

// layoutFor picks the frame for page name.
func layoutFor(name string) string {
	switch {
	case strings.HasPrefix(name, "auth/"), name == "core/error":
		return LayoutAuth
	case strings.HasPrefix(name, "board/"):
		return LayoutBoard
	}
	return LayoutApp
}

// Renderer executes page templates.
type Renderer struct {
	pages  map[string]*template.Template
	assets *Assets
	site   func(*http.Request) Site
	log    *slog.Logger
}

// NewRenderer parses every template. The layout and partials live in
// templates/_layout and templates/_partials; every other
// templates/<feature>/<page>.html is a page, named "<feature>/<page>", that
// defines "content".
func NewRenderer(assets *Assets, site func(*http.Request) Site, log *slog.Logger) (*Renderer, error) {
	sub, err := fs.Sub(templateFS, "templates")
	if err != nil {
		return nil, err
	}
	rd := &Renderer{pages: map[string]*template.Template{}, assets: assets, site: site, log: log}
	base := template.New("").Funcs(rd.funcs())
	for _, dir := range []string{"_layout", "_partials"} {
		if base, err = base.ParseFS(sub, dir+"/*.html"); err != nil {
			return nil, fmt.Errorf("parse %s: %w", dir, err)
		}
	}
	err = fs.WalkDir(sub, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".html") || strings.HasPrefix(p, "_") {
			return err
		}
		t, err := base.Clone()
		if err != nil {
			return err
		}
		b, err := fs.ReadFile(sub, p)
		if err != nil {
			return err
		}
		if _, err := t.New(p).Parse(string(b)); err != nil {
			return fmt.Errorf("parse %s: %w", p, err)
		}
		rd.pages[strings.TrimSuffix(p, ".html")] = t
		return nil
	})
	return rd, err
}

// Assets returns the static assets the renderer links.
func (rd *Renderer) Assets() *Assets { return rd.assets }

// Page renders a full page.
func (rd *Renderer) Page(w http.ResponseWriter, r *http.Request, status int, name string, p Page) {
	t, ok := rd.pages[name]
	if !ok {
		rd.log.Error("unknown template", "name", name)
		http.Error(w, "template missing", http.StatusInternalServerError)
		return
	}
	v := view{Page: p, P: auth.FromContext(r.Context()), Path: r.URL.Path, Layout: layoutFor(name)}
	if rd.site != nil {
		v.Site = rd.site(r)
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "base", v); err != nil {
		rd.log.Error("render", "template", name, "err", err)
		http.Error(w, "render failed", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	if h.Get("Cache-Control") == "" {
		h.Set("Cache-Control", "no-store")
	}
	if p.NoReferrer {
		h.Set("Referrer-Policy", "no-referrer")
	}
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}

func (rd *Renderer) funcs() template.FuncMap {
	return template.FuncMap{
		"asset":    func(p string) (string, error) { return rd.assets.URL(p) },
		"hasAsset": func(p string) bool { return rd.assets.Has(p) },
		"version":  func() string { return version.Version },
		"commit":   version.Short,
		"dict": func(kv ...any) (map[string]any, error) {
			if len(kv)%2 != 0 {
				return nil, fmt.Errorf("dict: odd number of arguments")
			}
			m := make(map[string]any, len(kv)/2)
			for i := 0; i < len(kv); i += 2 {
				k, ok := kv[i].(string)
				if !ok {
					return nil, fmt.Errorf("dict: key %v is not a string", kv[i])
				}
				m[k] = kv[i+1]
			}
			return m, nil
		},
		"date": func(t time.Time) string { return t.UTC().Format("2006-01-02") },
		"plural": func(n int, one, many string) string {
			if n == 1 {
				return one
			}
			return many
		},
		"initial": func(s string) string {
			for _, r := range s {
				return strings.ToLower(string(r))
			}
			return ""
		},
	}
}
