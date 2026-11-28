package admin_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/testutil"
)

// A5: a password change rotates the session it was made from. The browser
// gets a fresh cookie, and the old value (perhaps copied by whoever made the
// owner change the password) no longer works, nor does any other session.
func TestSecA5PasswordChangeRotatesSession(t *testing.T) {
	s := server(t)
	ann := s.CreateUser(t, "ann", auth.RoleUser)
	hash, _ := auth.HashPassword(context.Background(), "the first password")
	if _, err := s.App.DB.W.ExecContext(context.Background(), `UPDATE users SET password_hash = ? WHERE id = ?`, hash, ann.ID); err != nil {
		t.Fatal(err)
	}
	c := s.SignIn(t, ann.ID)
	u, _ := url.Parse(s.URL)
	name := s.App.Accounts.SessionCookie()
	cookie := func(c *http.Client) string {
		for _, k := range c.Jar.Cookies(u) {
			if k.Name == name {
				return k.Value
			}
		}
		return ""
	}
	before := cookie(c)
	thief := s.Client()
	thief.Jar.SetCookies(u, []*http.Cookie{{Name: name, Value: before, Path: "/", Secure: true}})

	if st := call(t, s, c, "POST", "/api/me/password", map[string]string{"current": "the first password", "new": "a brand new password"}, nil); st != 204 {
		t.Fatalf("change: %d", st)
	}
	if after := cookie(c); after == "" || after == before {
		t.Errorf("session cookie not rotated")
	}
	if st := call(t, s, c, "GET", "/api/users", nil, nil); st != 200 {
		t.Errorf("the changing browser after the change: %d", st)
	}
	if st := call(t, s, thief, "GET", "/api/users", nil, nil); st != 401 {
		t.Errorf("the old session value after the change: %d", st)
	}
	var n int
	_ = s.App.DB.R.QueryRow(`SELECT count(*) FROM sessions WHERE user_id = ?`, ann.ID).Scan(&n)
	if n != 1 {
		t.Errorf("%d sessions left, want the new one only", n)
	}
	_ = testutil.Do
}
