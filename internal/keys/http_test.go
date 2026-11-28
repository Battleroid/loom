package keys

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/clientip"
	"github.com/Battleroid/loom/internal/web"
)

// fakeSessions signs in ann for the cookie sess=ann.
type fakeSessions struct{}

func (fakeSessions) Authenticate(r *http.Request) (*auth.Principal, error) {
	if c, err := r.Cookie("sess"); err == nil && c.Value == "ann" {
		return &auth.Principal{UserID: ann, Username: "ann", Role: auth.RoleAdmin, SessionID: "s1"}, nil
	}
	return nil, nil
}

// testRouter serves test routes, one per access level, behind the real
// Authenticate middleware and this env's key service.
func (e *testEnv) testRouter() http.Handler {
	errs := &web.ErrorPages{}
	rt := web.NewRouter("", errs)
	who := func(w http.ResponseWriter, r *http.Request) {
		p := auth.FromContext(r.Context())
		via := "anonymous"
		if p != nil {
			via = "session"
			if p.ViaKey() {
				via = "key"
			}
		}
		web.JSON(w, http.StatusOK, map[string]string{"via": via})
	}
	rt.HandleFunc("POST /api/t/write", who, web.Scope(auth.ScopeLibraryWrite))
	rt.HandleFunc("GET /api/t/read", who, web.SignedIn(), web.Scope(auth.ScopeLibraryRead))
	rt.HandleFunc("GET /api/t/read2", who, web.Scope(auth.ScopeLibraryRead), web.SignedIn())
	rt.HandleFunc("GET /api/t/session", who, web.SignedIn())
	rt.HandleFunc("POST /api/t/session", who, web.SignedIn())
	rt.HandleFunc("GET /api/t/public", who, web.Public())
	rt.HandleFunc("GET /api/t/admin", who, web.Admin())
	rt.HandleFunc("GET /api/t/board", who, web.Board())
	rt.HandleFunc("GET /t/page", who, web.SignedIn())
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	return web.Chain(rt.Handler(), clientip.Resolver{}.Middleware,
		web.Authenticate(fakeSessions{}, e.s, http.NewCrossOriginProtection(), errs, log))
}

type hdr map[string]string

func do(t *testing.T, h http.Handler, method, path string, headers hdr) (int, http.Header, string) {
	t.Helper()
	r := httptest.NewRequest(method, "https://loom.example.com"+path, nil)
	r.RemoteAddr = "198.51.100.7:4000"
	for k, v := range headers {
		r.Header.Add(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code, w.Header(), strings.TrimSpace(w.Body.String())
}

func TestScopeRoutes(t *testing.T) {
	e := newTestEnv(t)
	e.user(ann, "ann", auth.RoleAdmin)
	h := e.testRouter()
	write, _ := e.key(ann, NewKey{Scopes: []auth.Scope{auth.ScopeLibraryWrite}})
	read, _ := e.key(ann, NewKey{Name: "r", Scopes: []auth.Scope{auth.ScopeLibraryRead}})
	both, _ := e.key(ann, NewKey{Name: "rw", Scopes: []auth.Scope{auth.ScopeLibraryRead, auth.ScopeLibraryWrite}})
	bearer := func(tok string) hdr { return hdr{"Authorization": "Bearer " + tok} }
	// A cross-site browser request, as a page on another origin would send it.
	cross := func(h hdr) hdr {
		h["Sec-Fetch-Site"] = "cross-site"
		h["Origin"] = "https://evil.example"
		return h
	}

	cases := []struct {
		name   string
		method string
		path   string
		h      hdr
		want   int
		via    string
	}{
		// Scope enforcement.
		{"write key, write route", "POST", "/api/t/write", bearer(write), 200, "key"},
		{"read key, write route", "POST", "/api/t/write", bearer(read), 403, ""},
		{"read key, read route", "GET", "/api/t/read", bearer(read), 200, "key"},
		{"read key, read route (options in either order)", "GET", "/api/t/read2", bearer(read), 200, "key"},
		{"write key, read route", "GET", "/api/t/read", bearer(write), 403, ""},
		{"both scopes", "GET", "/api/t/read", bearer(both), 200, "key"},
		{"session on a scope route", "GET", "/api/t/read", hdr{"Cookie": "sess=ann"}, 200, "session"},
		{"nobody on a scope route", "GET", "/api/t/read", hdr{}, 401, ""},
		// A key never acts as a session, an admin, a board visitor or even
		// an anonymous caller.
		{"key on a session route", "GET", "/api/t/session", bearer(both), 403, ""},
		{"key on a session POST", "POST", "/api/t/session", bearer(both), 403, ""},
		{"key on an admin route", "GET", "/api/t/admin", bearer(both), 403, ""},
		{"key on a board route", "GET", "/api/t/board", bearer(both), 403, ""},
		{"key on a public route", "GET", "/api/t/public", bearer(both), 403, ""},
		{"key on a page", "GET", "/t/page", bearer(both), 403, ""},
		{"key on nothing", "GET", "/api/t/none", bearer(both), 403, ""},
		// CSRF: a bearer request has no cookies, so the cross-origin check
		// does not apply; a cookie request still gets it.
		{"cross-site bearer POST", "POST", "/api/t/write", cross(bearer(write)), 200, "key"},
		{"cross-site cookie POST", "POST", "/api/t/write", cross(hdr{"Cookie": "sess=ann"}), 403, ""},
		// Cookie and bearer together are refused, whichever cookie it is.
		{"cookie and bearer", "POST", "/api/t/write", hdr{"Authorization": "Bearer " + write, "Cookie": "sess=ann"}, 400, ""},
		{"any cookie and bearer", "GET", "/api/t/read", hdr{"Authorization": "Bearer " + read, "Cookie": "theme=dark"}, 400, ""},
		{"cookie and a bad bearer", "GET", "/api/t/session", hdr{"Authorization": "Bearer nope", "Cookie": "sess=ann"}, 400, ""},
		// Other schemes are not keys: a proxy's Basic auth leaves the session alone.
		{"basic and a session", "GET", "/api/t/session", hdr{"Authorization": "Basic dTpw", "Cookie": "sess=ann"}, 200, "session"},
		{"basic alone on a scope route", "GET", "/api/t/read", hdr{"Authorization": "Basic dTpw"}, 401, ""},
		// Malformed bearer headers are refused, never anonymous.
		{"bearer without a token", "GET", "/api/t/public", hdr{"Authorization": "Bearer"}, 401, ""},
		{"lowercase scheme", "POST", "/api/t/write", hdr{"Authorization": "bearer " + write}, 200, "key"},
		{"two bearer headers", "POST", "/api/t/write", hdr{"Authorization": "Bearer " + write}, 401, ""},
	}
	// The last case sends its header twice.
	for i, c := range cases {
		if i == len(cases)-1 {
			r := httptest.NewRequest(c.method, "https://loom.example.com"+c.path, nil)
			r.Header.Add("Authorization", "Bearer "+write)
			r.Header.Add("Authorization", "Bearer "+write)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != c.want {
				t.Errorf("%s: %d, want %d", c.name, w.Code, c.want)
			}
			continue
		}
		code, _, body := do(t, h, c.method, c.path, c.h)
		if code != c.want || (c.via != "" && body != `{"via":"`+c.via+`"}`) {
			t.Errorf("%s: %d %s, want %d %s", c.name, code, body, c.want, c.via)
		}
		if code >= 400 && !strings.HasPrefix(body, `{"error":`) {
			t.Errorf("%s: error is not JSON: %s", c.name, body)
		}
	}
}

func TestBearerErrorsLookAlike(t *testing.T) {
	e := newTestEnv(t)
	e.user(ann, "ann", auth.RoleUser)
	h := e.testRouter()
	good, k := e.key(ann, NewKey{})
	revoked, rk := e.key(ann, NewKey{Name: "r"})
	if err := e.s.store.Revoke(t.Context(), ann, rk.ID, auditNone()); err != nil {
		t.Fatal(err)
	}
	unknown, _ := newToken()
	bodies := map[string]bool{}
	for name, tok := range map[string]string{
		"unknown":  unknown,
		"revoked":  revoked,
		"garbage":  "nope",
		"off by 1": flipAt(good, 9),
	} {
		code, h, body := do(t, h, "POST", "/api/t/write", hdr{"Authorization": "Bearer " + tok})
		if code != 401 || h.Get("WWW-Authenticate") != `Bearer realm="loom"` || h.Get("Cache-Control") != "no-store" {
			t.Errorf("%s: %d %v", name, code, h)
		}
		bodies[body] = true
	}
	if len(bodies) != 1 {
		t.Errorf("error bodies differ: %v", bodies)
	}
	// Revoking is immediate.
	if code, _, _ := do(t, h, "POST", "/api/t/write", hdr{"Authorization": "Bearer " + good}); code != 200 {
		t.Fatalf("good key: %d", code)
	}
	if err := e.s.store.Revoke(t.Context(), ann, k.ID, auditNone()); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := do(t, h, "POST", "/api/t/write", hdr{"Authorization": "Bearer " + good}); code != 401 {
		t.Fatalf("revoked key: %d", code)
	}
}

func TestRateLimitAnswer(t *testing.T) {
	e := newTestEnv(t)
	e.user(ann, "ann", auth.RoleUser)
	h := e.testRouter()
	tok, _ := e.key(ann, NewKey{})
	for range KeyRate {
		if code, _, _ := do(t, h, "POST", "/api/t/write", hdr{"Authorization": "Bearer " + tok}); code != 200 {
			t.Fatalf("within budget: %d", code)
		}
	}
	code, hd, body := do(t, h, "POST", "/api/t/write", hdr{"Authorization": "Bearer " + tok})
	if code != 429 || hd.Get("Retry-After") == "" || !strings.Contains(body, "this key") {
		t.Fatalf("over budget: %d %v %s", code, hd, body)
	}
}

func auditNone() accounts.AuditEntry { return accounts.AuditEntry{} }
