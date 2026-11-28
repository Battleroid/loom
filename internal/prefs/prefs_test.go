package prefs_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/testutil"
)

func TestPrefs(t *testing.T) {
	s := testutil.NewServer(t)
	ann := s.SignIn(t, s.CreateUser(t, "ann", auth.RoleUser).ID)
	bob := s.SignIn(t, s.CreateUser(t, "bob", auth.RoleUser).ID)
	do := func(c *http.Client, method, body string) (int, string) {
		t.Helper()
		var req *http.Request
		if body == "" {
			req = s.Request(t, method, "/api/me/prefs", nil)
		} else {
			req = s.Request(t, method, "/api/me/prefs", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
		}
		res, b := testutil.Do(t, c, req)
		return res.StatusCode, strings.TrimSpace(b)
	}
	if code, b := do(ann, "GET", ""); code != 200 || b != `{"linkShow":""}` {
		t.Fatalf("empty: %d %s", code, b)
	}
	if code, b := do(ann, "PUT", `{"linkShow":"media"}`); code != 200 || b != `{"linkShow":"media"}` {
		t.Fatalf("put: %d %s", code, b)
	}
	if code, b := do(ann, "GET", ""); code != 200 || b != `{"linkShow":"media"}` {
		t.Fatalf("read back: %d %s", code, b)
	}
	// An empty body changes nothing; "" clears.
	if code, b := do(ann, "PUT", `{}`); code != 200 || b != `{"linkShow":"media"}` {
		t.Errorf("no keys: %d %s", code, b)
	}
	for _, bad := range []string{`{"linkShow":"both"}`, `{"theme":"dark"}`, `{"linkShow":1}`, `not json`} {
		if code, b := do(ann, "PUT", bad); code != 400 || !strings.HasPrefix(b, `{"error":`) {
			t.Errorf("%s: %d %s", bad, code, b)
		}
	}
	// Each user has their own.
	if code, b := do(bob, "GET", ""); code != 200 || b != `{"linkShow":""}` {
		t.Errorf("bob: %d %s", code, b)
	}
	if code, b := do(ann, "PUT", `{"linkShow":""}`); code != 200 || b != `{"linkShow":""}` {
		t.Errorf("clear: %d %s", code, b)
	}
	if code, _ := do(s.Client(), "GET", ""); code != 401 {
		t.Errorf("anonymous: %d", code)
	}
}
