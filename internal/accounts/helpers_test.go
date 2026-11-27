package accounts_test

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/testutil"
)

const pw = "correct horse battery"

func createUser(t *testing.T, s *testutil.Server, name, email string, role auth.Role) *accounts.User {
	t.Helper()
	ctx := context.Background()
	hash, err := auth.HashPassword(ctx, pw)
	if err != nil {
		t.Fatal(err)
	}
	u, err := s.App.Accounts.Store().CreateUser(ctx, accounts.NewUser{Username: name, Email: email, EmailVerified: email != "", PasswordHash: hash, Role: role}, accounts.AuditEntry{})
	if err != nil {
		t.Fatal(err)
	}
	return u
}

type response struct {
	StatusCode int
	Header     http.Header
}

// browser is one cookie jar talking to the test server like a browser.
type browser struct {
	t *testing.T
	s *testutil.Server
	c *http.Client
}

func newBrowser(t *testing.T, s *testutil.Server) *browser {
	return &browser{t: t, s: s, c: s.Client()}
}

func (b *browser) do(req *http.Request) (*response, string) {
	b.t.Helper()
	res, err := b.c.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	body, _ := io.ReadAll(res.Body)
	return &response{StatusCode: res.StatusCode, Header: res.Header}, string(body)
}

func (b *browser) get(path string) (*response, string) {
	b.t.Helper()
	return b.do(b.s.Request(b.t, "GET", path, nil))
}

// getURL fetches an absolute URL (the stub provider) without same-origin headers.
func (b *browser) getURL(u string) (*response, string) {
	b.t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), "GET", u, nil)
	if err != nil {
		b.t.Fatal(err)
	}
	return b.do(req)
}

func (b *browser) post(path string, form url.Values, mut ...func(*http.Request)) (*response, string) {
	b.t.Helper()
	req := b.s.Request(b.t, "POST", path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, m := range mut {
		m(req)
	}
	return b.do(req)
}

func (b *browser) login(login, password string) *response {
	b.t.Helper()
	res, _ := b.post("/login", url.Values{"username": {login}, "password": {password}})
	return res
}

// cookie returns the jar's value for name ("" when absent).
func (b *browser) cookie(name string) string {
	u, _ := url.Parse(b.s.URL)
	for _, c := range b.c.Jar.Cookies(u) {
		if c.Name == name {
			return c.Value
		}
	}
	return ""
}

var userRE = regexp.MustCompile(`<span class="loom-bar__user">([^<]*)</span>`)

// whoami returns the signed-in username from the projects page, or "".
func (b *browser) whoami() string {
	b.t.Helper()
	res, body := b.get("/")
	if res.StatusCode != http.StatusOK {
		return ""
	}
	m := userRE.FindStringSubmatch(body)
	if m == nil {
		b.t.Fatal("no username on the projects page")
	}
	return m[1]
}

func countAudit(t *testing.T, s *testutil.Server, action string) int {
	t.Helper()
	var n int
	if err := s.App.DB.R.QueryRow(`SELECT count(*) FROM audit_log WHERE action = ?`, action).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
