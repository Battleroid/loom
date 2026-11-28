package web

import (
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/Battleroid/loom/internal/auth"
)

// The policy is exactly the one in docs/contracts.md.
func TestCSPMatchesContract(t *testing.T) {
	got := NewCSP("https://loom.example.com", "wss://loom.example.com")
	want := "default-src 'none'; script-src https://loom.example.com/static/; style-src https://loom.example.com/static/; " +
		"img-src 'self' data: blob:; media-src 'self' blob:; font-src 'self'; connect-src 'self' wss://loom.example.com; " +
		"frame-src https://www.youtube-nocookie.com https://platform.twitter.com https://www.instagram.com; " +
		"form-action 'self'; base-uri 'none'; frame-ancestors 'none'"
	if got != want {
		t.Fatalf("CSP\n got %s\nwant %s", got, want)
	}
}

// No template carries an inline style, script or event handler (CLAUDE.md).
func TestTemplatesHaveNoInlineStyleOrHandlers(t *testing.T) {
	style := regexp.MustCompile(`(?i)\sstyle\s*=`)
	handler := regexp.MustCompile(`(?i)\son[a-z]+\s*=`)
	inlineScript := regexp.MustCompile(`(?i)<script(?:\s[^>]*)?>[^<\s]`)
	n := 0
	err := fs.WalkDir(templateFS, "templates", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		n++
		b, err := fs.ReadFile(templateFS, p)
		if err != nil {
			return err
		}
		s := string(b)
		if m := style.FindString(s); m != "" {
			t.Errorf("%s has a style attribute: %q", p, m)
		}
		if m := handler.FindString(s); m != "" {
			t.Errorf("%s has an event handler attribute: %q", p, m)
		}
		// A JSON data block (a kit TableTools table's rows) is data, not script: CSP never runs it.
		for _, m := range inlineScript.FindAllString(s, -1) {
			if !strings.Contains(m, `type="application/json"`) {
				t.Errorf("%s has an inline script: %q", p, m)
			}
		}
		return nil
	})
	if err != nil || n == 0 {
		t.Fatalf("walk: %d files, %v", n, err)
	}
}

// The preloads must name exactly the URLs patchbay.css requests, or the
// browser fetches each font twice.
func TestFontPreloadsMatchCSS(t *testing.T) {
	b, err := staticFS.ReadFile("static/vendor/patchbay/patchbay.css")
	if err != nil {
		t.Fatal(err)
	}
	base, err := templateFS.ReadFile("templates/_layout/base.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"SourceSerif4-Variable.woff2", "ObelMono-VF.woff2"} {
		if !strings.Contains(string(b), `url("fonts/`+f+`")`) {
			t.Errorf("patchbay.css no longer requests fonts/%s", f)
		}
		if !strings.Contains(string(base), `<link rel="preload" as="font" type="font/woff2" crossorigin href="/static/vendor/patchbay/fonts/`+f+`">`) {
			t.Errorf("base.html lacks the preload for %s", f)
		}
	}
}

// app.js binds the kit on #board-chrome only when it exists, never on the
// whole board page (so never inside #canvas-root).
func TestAppJSScopesPbInitOnBoards(t *testing.T) {
	b, err := staticFS.ReadFile("static/js/app.js")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, "from '/static/vendor/patchbay/patchbay.mjs'") || !strings.Contains(s, "getElementById('board-chrome')") ||
		!strings.Contains(s, "pbInit(chrome)") || strings.Contains(s, "canvas-root\")") {
		t.Fatal("app.js does not scope pbInit to #board-chrome")
	}
}

func testRenderer(t *testing.T) *Renderer {
	t.Helper()
	assets, err := NewAssets()
	if err != nil {
		t.Fatal(err)
	}
	rd, err := NewRenderer(assets, func(*http.Request) Site { return Site{Name: "loom", PasswordLogin: true} }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return rd
}

func TestRouterAccess(t *testing.T) {
	errs := &ErrorPages{R: testRenderer(t)}
	rt := NewRouter("default-src 'none'", errs)
	ok := func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "ok") }
	rt.HandleFunc("GET /pub", ok, Public())
	rt.HandleFunc("GET /me", ok, SignedIn())
	rt.HandleFunc("GET /api/me", ok, SignedIn())
	rt.HandleFunc("GET /admin", ok, Admin())
	rt.HandleFunc("GET /b/{id}", ok, Board())
	func() {
		defer func() {
			if recover() == nil {
				t.Error("a route without access did not panic")
			}
		}()
		rt.HandleFunc("GET /nope", ok)
	}()
	h := rt.Handler()
	do := func(path string, p *auth.Principal) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		if p != nil {
			r = r.WithContext(auth.WithPrincipal(r.Context(), p))
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	user := &auth.Principal{UserID: "u", Role: auth.RoleUser}
	admin := &auth.Principal{UserID: "a", Role: auth.RoleAdmin}
	cases := []struct {
		path string
		p    *auth.Principal
		code int
	}{
		{"/pub", nil, 200},
		{"/me", nil, http.StatusSeeOther},
		{"/api/me", nil, http.StatusUnauthorized},
		{"/me", user, 200},
		{"/admin", user, http.StatusForbidden},
		{"/admin", admin, 200},
		{"/b/x", nil, 200}, // the handler resolves board access itself
		{"/nowhere", nil, 404},
	}
	for _, c := range cases {
		w := do(c.path, c.p)
		if w.Code != c.code {
			t.Errorf("%s as %v: %d, want %d", c.path, c.p, w.Code, c.code)
		}
		if w.Header().Get("Content-Security-Policy") == "" {
			t.Errorf("%s: no CSP", c.path)
		}
	}
	if w := do("/me", nil); w.Header().Get("Location") != "/login?next=%2Fme" {
		t.Errorf("login redirect %q", w.Header().Get("Location"))
	}
	if w := do("/api/me", nil); !strings.Contains(w.Body.String(), `{"error":"Sign in first."}`) || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
		t.Errorf("api error %q", w.Body.String())
	}
}

func TestSafeNext(t *testing.T) {
	for in, want := range map[string]string{
		"": "/", "/b/x": "/b/x", "/b/x?y=1": "/b/x?y=1", "//evil.example": "/", "/\\evil": "/",
		"https://evil.example/": "/", "b/x": "/",
	} {
		if got := SafeNext(in); got != want {
			t.Errorf("SafeNext(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStaticServing(t *testing.T) {
	a, err := NewAssets()
	if err != nil {
		t.Fatal(err)
	}
	h := a.Handler()
	get := func(url string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", url, nil))
		return w
	}
	if w := get("/static/vendor/patchbay/patchbay.mjs"); w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/javascript") {
		t.Errorf("patchbay.mjs: %d %q", w.Code, w.Header().Get("Content-Type"))
	}
	u, _ := a.URL("css/app.css")
	if cc := get(u).Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
		t.Errorf("versioned app.css: %q", cc)
	}
	for _, p := range []string{"/static/vendor/VENDOR.md", "/static/vendor/patchbay/LICENSE", "/static/nope.js"} {
		if w := get(p); w.Code != 404 {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
	if !a.Has("js/app.js") || a.Has("canvas/nope.js") {
		t.Error("Has")
	}
}
