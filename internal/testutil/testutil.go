// Package testutil starts a full loom server for integration tests.
package testutil

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/app"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/config"
	"github.com/Battleroid/loom/internal/mail"
)

// SyncSecret is the LOOM_SYNC_SECRET every test server uses.
var SyncSecret = strings.Repeat("y", 32)

// Server is a running test instance over TLS (so __Host- cookies work).
type Server struct {
	App      *app.App
	URL      string
	Internal *httptest.Server // the internal listener
	srv      *httptest.Server
}

// Option adjusts the server before it starts.
type Option func(*setup)

type setup struct {
	env        map[string]string
	oidcClient *http.Client
	mail       mail.Sender
	logw       io.Writer
	host       string
}

// Env sets a LOOM_* variable (without the prefix), e.g. Env("OIDC_NAME", "Gitea").
func Env(k, v string) Option { return func(s *setup) { s.env["LOOM_"+k] = v } }

// Mail replaces the mail sender (a *mail.Fake records what would be sent).
func Mail(m mail.Sender) Option { return func(s *setup) { s.mail = m } }

// OIDCClient sets the HTTP client the server uses to reach the OIDC provider.
func OIDCClient(c *http.Client) Option { return func(s *setup) { s.oidcClient = c } }

// Host serves the instance as https://host:<port> (LOOM_PUBLIC_URL) instead
// of 127.0.0.1, for passkeys: WebAuthn refuses IP addresses. Clients
// still reach the test listener. host must be in the test certificate
// ("example.com").
func Host(host string) Option { return func(s *setup) { s.host = host } }

// LogTo sends the server's log to w (safe for concurrent writes).
func LogTo(w io.Writer) Option { return func(s *setup) { s.logw = w } }

// NewServer starts an instance with a temp data dir.
func NewServer(t testing.TB, opts ...Option) *Server {
	t.Helper()
	s := &setup{env: map[string]string{
		"LOOM_SECRET_KEY":  strings.Repeat("t", 32),
		"LOOM_SYNC_SECRET": SyncSecret,
		"LOOM_DATA_DIR":    t.TempDir(),
	}}
	for _, o := range opts {
		o(s)
	}
	var h atomic.Value // http.Handler, set once the app exists
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.Load().(http.Handler).ServeHTTP(w, r)
	}))
	ts.StartTLS()
	t.Cleanup(ts.Close)
	s.env["LOOM_PUBLIC_URL"] = ts.URL
	if s.host != "" {
		s.env["LOOM_PUBLIC_URL"] = "https://" + net.JoinHostPort(s.host, ts.URL[strings.LastIndex(ts.URL, ":")+1:])
	}
	cfg, err := config.Load(func(k string) string { return s.env[k] })
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	var logw io.Writer = io.Discard
	if os.Getenv("LOOM_TEST_LOG") != "" {
		logw = os.Stderr
	}
	if s.logw != nil {
		logw = s.logw
	}
	log := slog.New(slog.NewTextHandler(logw, &slog.HandlerOptions{Level: slog.LevelDebug}))
	a, err := app.New(context.Background(), cfg, log, app.Options{OIDCClient: s.oidcClient, Mail: s.mail})
	if err != nil {
		t.Fatalf("app: %v", err)
	}
	t.Cleanup(func() { _ = a.Close() })
	h.Store(a.Handler())
	in := httptest.NewServer(a.InternalHandler())
	t.Cleanup(in.Close)
	return &Server{App: a, URL: s.env["LOOM_PUBLIC_URL"], Internal: in, srv: ts}
}

// Client returns an HTTPS client with its own cookie jar (one browser) that
// does not follow redirects.
func (s *Server) Client() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{
		Transport:     s.transport(),
		Jar:           jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// Request builds a request to path with same-origin headers, as a browser
// sends them, so cookie-authenticated POSTs pass the CSRF check.
func (s *Server) Request(t testing.TB, method, path string, body io.Reader) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), method, s.URL+path, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Origin", s.URL)
	return req
}

// Do sends req with c and returns the response and body.
func Do(t testing.TB, c *http.Client, req *http.Request) (*http.Response, string) {
	t.Helper()
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res, string(b)
}

// CreateUser makes an account without a password (fast: no argon2).
func (s *Server) CreateUser(t testing.TB, username string, role auth.Role) *accounts.User {
	t.Helper()
	u, err := s.App.Accounts.Store().CreateUser(context.Background(), accounts.NewUser{Username: username, Role: role}, accounts.AuditEntry{})
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// SignIn returns a client signed in as uid, with a session made directly in
// the database (no password hashing).
func (s *Server) SignIn(t testing.TB, uid string) *http.Client {
	t.Helper()
	var raw string
	err := s.App.DB.Tx(context.Background(), func(tx *sql.Tx) error {
		var err error
		raw, err = s.App.Accounts.Sessions().Create(context.Background(), tx, uid, "", "test")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	c := s.Client()
	u, _ := url.Parse(s.URL)
	c.Jar.SetCookies(u, []*http.Cookie{{Name: s.App.Accounts.SessionCookie(), Value: raw, Path: "/", Secure: true}})
	return c
}

// transport trusts the test certificate and dials the test listener
// whatever host the URL names (Host).
func (s *Server) transport() http.RoundTripper {
	t := s.srv.Client().Transport.(*http.Transport).Clone()
	addr := s.srv.Listener.Addr().String()
	public := strings.TrimPrefix(s.URL, "https://")
	t.DialContext = func(ctx context.Context, network, to string) (net.Conn, error) {
		if to == public {
			to = addr
		}
		var d net.Dialer
		return d.DialContext(ctx, network, to)
	}
	return t
}
