package admin_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/testutil"
)

func call(t *testing.T, s *testutil.Server, c *http.Client, method, path string, body any, out any) int {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = strings.NewReader(string(b))
	}
	req := s.Request(t, method, path, rd)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, text := testutil.Do(t, c, req)
	if out != nil && text != "" {
		if err := json.Unmarshal([]byte(text), out); err != nil {
			t.Fatalf("%s %s: %d %q", method, path, res.StatusCode, text)
		}
	}
	return res.StatusCode
}

// A closed port: kicks fail fast and are only logged.
func server(t *testing.T) *testutil.Server {
	return testutil.NewServer(t, testutil.Env("SYNC_INTERNAL_URL", "http://127.0.0.1:1"))
}

func TestAdminUsers(t *testing.T) {
	s := server(t)
	root := s.CreateUser(t, "root", auth.RoleAdmin)
	ann := s.CreateUser(t, "ann", auth.RoleUser)
	rc := s.SignIn(t, root.ID)
	ac := s.SignIn(t, ann.ID)

	if st := call(t, s, ac, "GET", "/api/admin/users", nil, nil); st != 403 {
		t.Errorf("non-admin list: %d", st)
	}
	if res, _ := testutil.Do(t, ac, s.Request(t, "GET", "/admin/users", nil)); res.StatusCode != 403 {
		t.Errorf("non-admin page: %d", res.StatusCode)
	}
	res, body := testutil.Do(t, rc, s.Request(t, "GET", "/admin/users", nil))
	if res.StatusCode != 200 || !strings.Contains(body, `data-user-id="`+ann.ID+`"`) || !strings.Contains(body, "data-users-table") {
		t.Errorf("admin page %d", res.StatusCode)
	}

	var created struct {
		User struct {
			ID, Username, Role string
			HasPassword        bool
		}
	}
	if st := call(t, s, rc, "POST", "/api/admin/users", map[string]any{"username": "dee", "email": "dee@example.test", "password": "short"}, nil); st != 422 {
		t.Errorf("short password: %d", st)
	}
	if st := call(t, s, rc, "POST", "/api/admin/users", map[string]any{"username": "dee", "email": "dee@example.test", "password": "a long first password", "admin": true}, &created); st != 201 ||
		created.User.Username != "dee" || created.User.Role != "admin" || !created.User.HasPassword {
		t.Errorf("create: %d %+v", st, created)
	}
	if st := call(t, s, rc, "POST", "/api/admin/users", map[string]any{"username": "DEE", "password": "a long first password"}, nil); st != 409 {
		t.Errorf("duplicate: %d", st)
	}

	// Self-changes and the last admin are refused.
	if st := call(t, s, rc, "PATCH", "/api/admin/users/"+root.ID, map[string]string{"status": "disabled"}, nil); st != 409 {
		t.Errorf("disable self: %d", st)
	}
	// dee would first have to change her temporary password (password_test.go).
	_, _ = s.App.DB.W.Exec(`UPDATE users SET must_change_password = 0 WHERE id = ?`, created.User.ID)
	dc := s.SignIn(t, created.User.ID)
	if st := call(t, s, dc, "PATCH", "/api/admin/users/"+root.ID, map[string]string{"role": "user"}, nil); st != 200 {
		t.Errorf("demote another admin: %d", st)
	}
	if st := call(t, s, s.SignIn(t, created.User.ID), "PATCH", "/api/admin/users/"+root.ID, map[string]string{"role": "admin"}, nil); st != 200 {
		t.Errorf("promote back: %d", st)
	}
	if st := call(t, s, rc, "PATCH", "/api/admin/users/"+created.User.ID, map[string]string{"status": "disabled"}, nil); st != 200 {
		t.Errorf("disable dee: %d", st)
	}
	// A disabled admin's sessions are gone.
	if st := call(t, s, dc, "GET", "/api/admin/users", nil, nil); st != 401 {
		t.Errorf("disabled admin's session: %d", st)
	}
	var n int
	_ = s.App.DB.R.QueryRowContext(context.Background(), `SELECT count(*) FROM sessions WHERE user_id = ?`, created.User.ID).Scan(&n)
	if n != 0 {
		t.Errorf("disabled user keeps %d sessions", n)
	}
}

func TestSettings(t *testing.T) {
	s := server(t)
	ann := s.CreateUser(t, "ann", auth.RoleUser)
	c := s.SignIn(t, ann.ID)
	res, body := testutil.Do(t, c, s.Request(t, "GET", "/settings", nil))
	if res.StatusCode != 200 || !strings.Contains(body, "data-settings-profile") || !strings.Contains(body, "no SSO account linked") {
		t.Errorf("settings page %d", res.StatusCode)
	}
	var out struct{ Name string }
	if st := call(t, s, c, "PATCH", "/api/me", map[string]string{"displayName": "  Ann   Ash "}, &out); st != 200 || out.Name != "Ann Ash" {
		t.Errorf("display name: %d %+v", st, out)
	}
	if st := call(t, s, c, "PATCH", "/api/me", map[string]string{"displayName": strings.Repeat("x", 65)}, nil); st != 422 {
		t.Errorf("long name: %d", st)
	}
	// ann has no password (SSO-only in effect).
	if st := call(t, s, c, "POST", "/api/me/password", map[string]string{"current": "", "new": "a brand new password"}, nil); st != 409 {
		t.Errorf("no password: %d", st)
	}
	// Give her one, then change it: other sessions end, this one stays.
	hash, _ := auth.HashPassword(context.Background(), "the first password")
	s.App.DB.W.ExecContext(context.Background(), `UPDATE users SET password_hash = ? WHERE id = ?`, hash, ann.ID)
	other := s.SignIn(t, ann.ID)
	if st := call(t, s, c, "POST", "/api/me/password", map[string]string{"current": "wrong password", "new": "a brand new password"}, nil); st != 422 {
		t.Errorf("wrong current: %d", st)
	}
	if st := call(t, s, c, "POST", "/api/me/password", map[string]string{"current": "the first password", "new": "short"}, nil); st != 422 {
		t.Errorf("short new: %d", st)
	}
	if st := call(t, s, c, "POST", "/api/me/password", map[string]string{"current": "the first password", "new": "a brand new password"}, nil); st != 204 {
		t.Errorf("change: %d", st)
	}
	if st := call(t, s, c, "GET", "/api/users", nil, nil); st != 200 {
		t.Errorf("own session after change: %d", st)
	}
	if st := call(t, s, other, "GET", "/api/users", nil, nil); st != 401 {
		t.Errorf("other session after change: %d", st)
	}
}
