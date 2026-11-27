package accounts_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/testutil"
)

func TestPasswordLogin(t *testing.T) {
	s := testutil.NewServer(t)
	createUser(t, s, "ann", "ann@example.com", auth.RoleUser)
	b := newBrowser(t, s)

	res, body := b.get("/login")
	if res.StatusCode != 200 || !strings.Contains(body, `data-form="login"`) || !strings.Contains(body, `name="username"`) ||
		!strings.Contains(body, `name="password"`) || !strings.Contains(body, `type="submit"`) {
		t.Fatalf("login page: %d", res.StatusCode)
	}
	if strings.Contains(body, "data-oidc-start") {
		t.Error("SSO button without SSO")
	}
	if res := b.login("ann", "wrong password"); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("wrong password: %d", res.StatusCode)
	}
	if res := b.login("nobody", pw); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("unknown user: %d", res.StatusCode)
	}
	res, _ = b.post("/login", url.Values{"username": {"ANN@example.com"}, "password": {pw}, "next": {"/b/x"}})
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/b/x" {
		t.Fatalf("login by email: %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	cookie := b.cookie("__Host-loom_session")
	if cookie == "" {
		t.Fatal("no __Host- session cookie")
	}
	if b.whoami() != "ann" {
		t.Fatal("not signed in")
	}
	if countAudit(t, s, "auth.login") != 1 || countAudit(t, s, "auth.login_failed") != 2 {
		t.Errorf("audit: %d logins, %d failures", countAudit(t, s, "auth.login"), countAudit(t, s, "auth.login_failed"))
	}
	// An offsite next is ignored.
	b2 := newBrowser(t, s)
	res, _ = b2.post("/login", url.Values{"username": {"ann"}, "password": {pw}, "next": {"//evil.example/x"}})
	if res.Header.Get("Location") != "/" {
		t.Errorf("offsite next: %q", res.Header.Get("Location"))
	}
	// Sign out ends the session server side.
	if res, _ := b.post("/logout", nil); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("logout: %d", res.StatusCode)
	}
	if b.whoami() != "" {
		t.Error("still signed in after logout")
	}
	p, _ := s.App.Accounts.Sessions().Principal(context.Background(), cookie)
	if p != nil {
		t.Error("session row survived logout")
	}
	// A cross-site POST is refused before anything else.
	res, _ = newBrowser(t, s).post("/login", url.Values{"username": {"ann"}, "password": {pw}}, func(r *http.Request) {
		r.Header.Set("Sec-Fetch-Site", "cross-site")
		r.Header.Set("Origin", "https://evil.example")
	})
	if res.StatusCode != http.StatusForbidden {
		t.Errorf("cross-site login: %d", res.StatusCode)
	}
}

func TestLoginRateLimitPerName(t *testing.T) {
	s := testutil.NewServer(t)
	b := newBrowser(t, s)
	codes := []int{}
	for range 6 {
		codes = append(codes, b.login("victim", "guess guess guess").StatusCode)
	}
	if codes[4] != http.StatusUnauthorized || codes[5] != http.StatusTooManyRequests {
		t.Fatalf("codes %v", codes)
	}
}

func TestPasswordLoginOff(t *testing.T) {
	s := testutil.NewServer(t, testutil.Env("PASSWORD_LOGIN", "false"), testutil.Env("OIDC_ISSUER", "https://127.0.0.1:1"),
		testutil.Env("OIDC_CLIENT_ID", "x"), testutil.Env("OIDC_CLIENT_SECRET", "y"))
	createUser(t, s, "ann", "", auth.RoleUser)
	b := newBrowser(t, s)
	_, body := b.get("/login")
	if strings.Contains(body, `name="password"`) || !strings.Contains(body, "data-oidc-start") {
		t.Error("password form shown, or SSO hidden")
	}
	if res := b.login("ann", pw); res.StatusCode != http.StatusForbidden {
		t.Errorf("password login while off: %d", res.StatusCode)
	}
	if _, ok, _ := s.App.Accounts.SetupURL(context.Background()); ok {
		t.Error("setup offered without password login")
	}
}

func TestFirstRunSetup(t *testing.T) {
	s := testutil.NewServer(t)
	ctx := context.Background()
	link, ok, err := s.App.Accounts.SetupURL(ctx)
	if err != nil || !ok || !strings.HasPrefix(link, s.URL+"/setup?token=") {
		t.Fatalf("setup url %q %v %v", link, ok, err)
	}
	token := strings.TrimPrefix(link, s.URL+"/setup?token=")
	b := newBrowser(t, s)
	if _, body := b.get("/login"); !strings.Contains(body, "No accounts yet") {
		t.Error("login page doesn't point at setup")
	}
	for _, bad := range []string{"/setup", "/setup?token=" + strings.Repeat("A", 43)} {
		if res, _ := b.get(bad); res.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %d", bad, res.StatusCode)
		}
	}
	res, body := b.get("/setup?token=" + token)
	if res.StatusCode != 200 || res.Header.Get("Referrer-Policy") != "no-referrer" || !strings.Contains(body, `data-form="setup"`) {
		t.Fatalf("setup page: %d %q", res.StatusCode, res.Header.Get("Referrer-Policy"))
	}
	if res, _ := b.post("/setup", url.Values{"token": {token}, "username": {"root"}, "password": {"short"}}); res.StatusCode != http.StatusUnprocessableEntity {
		t.Errorf("short password: %d", res.StatusCode)
	}
	// Two submissions at once: exactly one creates the admin.
	var wg sync.WaitGroup
	codes := make([]int, 2)
	for i, name := range []string{"root", "rival"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := newBrowser(t, s)
			res, _ := c.post("/setup", url.Values{"token": {token}, "username": {name}, "email": {name + "@example.com"}, "password": {"a long enough password"}})
			codes[i] = res.StatusCode
		}()
	}
	wg.Wait()
	if !((codes[0] == http.StatusSeeOther) != (codes[1] == http.StatusSeeOther)) || codes[0]+codes[1] != http.StatusSeeOther+http.StatusNotFound {
		t.Fatalf("concurrent setup codes %v", codes)
	}
	if n, _ := s.App.Accounts.Store().CountUsers(ctx); n != 1 {
		t.Fatalf("%d users", n)
	}
	// Setup is closed now, and the admin can sign in with the password.
	if res, _ := b.get("/setup?token=" + token); res.StatusCode != http.StatusNotFound {
		t.Errorf("setup after the first admin: %d", res.StatusCode)
	}
	if _, ok, _ := s.App.Accounts.SetupURL(ctx); ok {
		t.Error("setup still announced")
	}
	var name string
	var must int
	_ = s.App.DB.R.QueryRow(`SELECT username, must_change_password FROM users WHERE role = 'admin'`).Scan(&name, &must)
	if must != 0 {
		t.Error("the /setup admin must change their password")
	}
	if res := b.login(name, "a long enough password"); res.StatusCode != http.StatusSeeOther {
		t.Errorf("admin login: %d", res.StatusCode)
	}
}

func TestSetupClosedByCLIUser(t *testing.T) {
	s := testutil.NewServer(t)
	link, _, _ := s.App.Accounts.SetupURL(context.Background())
	s.CreateUser(t, "cli-admin", auth.RoleAdmin)
	if res, _ := newBrowser(t, s).get(strings.TrimPrefix(link, s.URL)); res.StatusCode != http.StatusNotFound {
		t.Errorf("setup after a CLI user: %d", res.StatusCode)
	}
}
