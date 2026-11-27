package admin_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/boards"
	"github.com/Battleroid/loom/internal/syncclient"
	"github.com/Battleroid/loom/internal/testutil"
)

// kickLog is a stand-in sidecar that records kicks by user.
type kickLog struct {
	mu    sync.Mutex
	kicks map[string][]syncclient.Kick // board -> kicks
}

func newKickServer(t *testing.T) (*kickLog, string) {
	k := &kickLog{kicks: map[string][]syncclient.Kick{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		var kk syncclient.Kick
		_ = json.NewDecoder(r.Body).Decode(&kk)
		k.mu.Lock()
		if len(parts) == 4 {
			k.kicks[parts[2]] = append(k.kicks[parts[2]], kk)
		}
		k.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)
	return k, srv.URL
}

// An account an admin creates has a temporary password: until its owner
// picks their own, pages go to /password and every API answers 403.
func TestForcedPasswordChange(t *testing.T) {
	kicks, url := newKickServer(t)
	s := testutil.NewServer(t, testutil.Env("SYNC_INTERNAL_URL", url))
	s.App.Share.Kicker().SetRecheck(0)
	root := s.CreateUser(t, "root", auth.RoleAdmin)
	rc := s.SignIn(t, root.ID)
	var created struct {
		User struct {
			ID                 string
			MustChangePassword bool
		}
	}
	if st := call(t, s, rc, "POST", "/api/admin/users", map[string]any{"username": "dee", "password": "a temporary password"}, &created); st != 201 || !created.User.MustChangePassword {
		t.Fatalf("create: %d %+v", st, created)
	}
	// A board dee can see, so the change has a socket to close.
	ctx := context.Background()
	bs := boards.NewStore(s.App.DB)
	p, _ := bs.CreateProject(ctx, created.User.ID, "dee's", accounts.AuditEntry{})
	b, _ := bs.CreateBoard(ctx, p.ID, created.User.ID, "b", accounts.AuditEntry{})

	dc := s.SignIn(t, created.User.ID)
	other := s.SignIn(t, created.User.ID)
	cases := []struct {
		method, path string
		status       int
		location     string // prefix
		jsonErr      bool
	}{
		{"GET", "/", 303, "/password?next=%2F", false},
		{"GET", "/b/" + b.ID, 303, "/password?next=%2Fb%2F" + b.ID, false},
		{"GET", "/settings", 303, "/password?next=%2Fsettings", false},
		{"GET", "/admin/users", 303, "/password?next=", false},
		{"GET", "/api/users", 403, "", true},
		{"POST", "/api/projects", 403, "", true},
		{"POST", "/api/boards/" + b.ID + "/ticket", 403, "", true},
		{"PATCH", "/api/me", 403, "", true},
		{"GET", "/password", 200, "", false},
		{"GET", "/static/css/app.css", 200, "", false},
		{"GET", "/healthz", 200, "", false},
	}
	for _, c := range cases {
		req := s.Request(t, c.method, c.path, strings.NewReader("{}"))
		if strings.HasPrefix(c.path, "/api/") {
			req.Header.Set("Content-Type", "application/json")
		}
		res, body := testutil.Do(t, dc, req)
		if res.StatusCode != c.status || !strings.HasPrefix(res.Header.Get("Location"), c.location) {
			t.Errorf("%s %s: %d %q, want %d %q", c.method, c.path, res.StatusCode, res.Header.Get("Location"), c.status, c.location)
		}
		if c.jsonErr && !strings.Contains(body, `"error":"Change your temporary password first."`) {
			t.Errorf("%s %s: body %q", c.method, c.path, body)
		}
		if c.path == "/password" && !strings.Contains(body, `data-form="password-change"`) {
			t.Error("password page lacks its form")
		}
	}

	// Changing it: the same password is refused, a new one clears the flag,
	// signs out the other session and closes dee's sockets.
	changes := []struct {
		current, next string
		status        int
	}{
		{"a wrong password", "a brand new password", 422},
		{"a temporary password", "a temporary password", 422},
		{"a temporary password", "short", 422},
		{"a temporary password", "a brand new password", 204},
	}
	for _, c := range changes {
		if st := call(t, s, dc, "POST", "/api/me/password", map[string]string{"current": c.current, "new": c.next}, nil); st != c.status {
			t.Errorf("change %q -> %q: %d, want %d", c.current, c.next, st, c.status)
		}
	}
	if res, _ := testutil.Do(t, dc, s.Request(t, "GET", "/", nil)); res.StatusCode != 200 {
		t.Errorf("home after the change: %d", res.StatusCode)
	}
	if res, _ := testutil.Do(t, dc, s.Request(t, "GET", "/password", nil)); res.StatusCode != 303 || !strings.HasPrefix(res.Header.Get("Location"), "/settings") {
		t.Errorf("/password after the change: %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	if st := call(t, s, other, "GET", "/api/users", nil, nil); st != 401 {
		t.Errorf("other session after the change: %d", st)
	}
	kicks.mu.Lock()
	got := kicks.kicks[b.ID]
	kicks.mu.Unlock()
	if len(got) != 1 || got[0].UserID != created.User.ID || got[0].NewRole != "" {
		t.Errorf("kicks on dee's board %+v", got)
	}

	// Signing out works while flagged; an unflagged user never sees /password.
	var created2 struct{ User struct{ ID string } }
	call(t, s, rc, "POST", "/api/admin/users", map[string]any{"username": "eli", "password": "a temporary password"}, &created2)
	ec := s.SignIn(t, created2.User.ID)
	if res, _ := testutil.Do(t, ec, s.Request(t, "POST", "/logout", nil)); res.StatusCode != 303 || res.Header.Get("Location") != "/login" {
		t.Errorf("logout while flagged: %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	if res, _ := testutil.Do(t, rc, s.Request(t, "GET", "/", nil)); res.StatusCode != 200 {
		t.Errorf("unflagged admin home: %d", res.StatusCode)
	}
}

// A real sign-in with the temporary password lands on /password and comes
// back to where it was going.
func TestForcedPasswordChangeLogin(t *testing.T) {
	s := testutil.NewServer(t, testutil.Env("SYNC_INTERNAL_URL", "http://127.0.0.1:1"))
	hash, _ := auth.HashPassword(context.Background(), "a temporary password")
	if _, err := s.App.Accounts.Store().CreateUser(context.Background(), accounts.NewUser{Username: "fay", PasswordHash: hash, MustChangePassword: true}, accounts.AuditEntry{}); err != nil {
		t.Fatal(err)
	}
	c := s.Client()
	req := s.Request(t, "POST", "/login", strings.NewReader("username=fay&password=a+temporary+password&next=%2Fsettings"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, _ := testutil.Do(t, c, req)
	if res.StatusCode != 303 || res.Header.Get("Location") != "/settings" {
		t.Fatalf("login: %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	res, _ = testutil.Do(t, c, s.Request(t, "GET", "/settings", nil))
	if res.StatusCode != 303 || res.Header.Get("Location") != "/password?next=%2Fsettings" {
		t.Errorf("after login: %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	res, body := testutil.Do(t, c, s.Request(t, "GET", "/password?next=%2Fsettings", nil))
	if res.StatusCode != 200 || !strings.Contains(body, `data-next="/settings"`) {
		t.Errorf("password page: %d", res.StatusCode)
	}
}

// An SSO-only server (LOOM_PASSWORD_LOGIN=false) has no password to change,
// so a leftover must_change_password flag (an account an admin made with a
// temporary password before passwords were turned off) is ignored: the
// session reaches every page and API, and /password sends it to settings
// instead of a form it could never submit.
func TestForcedPasswordChangeIgnoredWhenPasswordsAreOff(t *testing.T) {
	s := testutil.NewServer(t, testutil.Env("SYNC_INTERNAL_URL", "http://127.0.0.1:1"),
		testutil.Env("PASSWORD_LOGIN", "false"), testutil.Env("OIDC_ISSUER", "https://127.0.0.1:1"),
		testutil.Env("OIDC_CLIENT_ID", "x"), testutil.Env("OIDC_CLIENT_SECRET", "y"))
	ctx := context.Background()
	hash, _ := auth.HashPassword(ctx, "a temporary password")
	u, err := s.App.Accounts.Store().CreateUser(ctx, accounts.NewUser{Username: "gus", PasswordHash: hash, MustChangePassword: true}, accounts.AuditEntry{})
	if err != nil {
		t.Fatal(err)
	}
	var must bool
	if err := s.App.DB.R.QueryRow(`SELECT must_change_password FROM users WHERE id = ?`, u.ID).Scan(&must); err != nil || !must {
		t.Fatalf("flag not stored: %v %v", must, err)
	}
	p, err := boards.NewStore(s.App.DB).CreateProject(ctx, u.ID, "p", accounts.AuditEntry{})
	if err != nil {
		t.Fatal(err)
	}
	c := s.SignIn(t, u.ID)
	for _, path := range []string{"/", "/settings", "/api/projects/" + p.ID + "/members"} {
		res, body := testutil.Do(t, c, s.Request(t, "GET", path, nil))
		if res.StatusCode != 200 {
			t.Errorf("%s: %d %q %.120s", path, res.StatusCode, res.Header.Get("Location"), body)
		}
	}
	res, _ := testutil.Do(t, c, s.Request(t, "GET", "/password", nil))
	if res.StatusCode != 303 || !strings.HasPrefix(res.Header.Get("Location"), "/settings") {
		t.Errorf("/password: %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	req := s.Request(t, "POST", "/api/me/password", strings.NewReader(`{"current":"a temporary password","new":"another long password"}`))
	req.Header.Set("Content-Type", "application/json")
	if res, _ := testutil.Do(t, c, req); res.StatusCode != http.StatusForbidden {
		t.Errorf("password change while passwords are off: %d", res.StatusCode)
	}
}
