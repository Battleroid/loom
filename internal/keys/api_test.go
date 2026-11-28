package keys_test

import (
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/testutil"
	"github.com/Battleroid/loom/internal/web"
)

func call(t *testing.T, s *testutil.Server, c *http.Client, method, path string, body any, headers map[string]string) (*http.Response, map[string]any) {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = strings.NewReader(string(b))
	}
	req := s.Request(t, method, path, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, raw := testutil.Do(t, c, req)
	var m map[string]any
	_ = json.Unmarshal([]byte(raw), &m)
	return res, m
}

// bare is a client with no cookie jar: what a script with a key looks like.
func bare(s *testutil.Server) *http.Client {
	c := s.Client()
	c.Jar = nil
	return c
}

func TestKeysAPI(t *testing.T) {
	s := testutil.NewServer(t)
	ann := s.CreateUser(t, "ann", auth.RoleUser)
	c := s.SignIn(t, ann.ID)

	res, m := call(t, s, c, "GET", "/api/me/keys", nil, nil)
	if res.StatusCode != 200 || len(m["keys"].([]any)) != 0 {
		t.Fatalf("empty list: %d %v", res.StatusCode, m)
	}
	res, m = call(t, s, c, "POST", "/api/me/keys", map[string]any{"name": "userscript", "scopes": []string{"library:write"}, "expiresIn": 86400}, nil)
	if res.StatusCode != 201 {
		t.Fatalf("create: %d %v", res.StatusCode, m)
	}
	token := m["token"].(string)
	key := m["key"].(map[string]any)
	if !regexp.MustCompile(`^loom_[A-Za-z0-9_-]{43}$`).MatchString(token) || key["hint"] != "loom_…"+token[44:] || key["status"] != "active" || key["expiresAt"] == nil || key["lastUsedAt"] != nil {
		t.Fatalf("created %q %v", token, key)
	}
	id := key["id"].(string)

	// The token is never stored or shown again.
	var stored int
	sum := sha256.Sum256([]byte(token))
	if err := s.App.DB.R.QueryRow(`SELECT count(*) FROM api_keys WHERE token_hash = ? AND hint = ? AND instr(name || scopes, ?) = 0`, sum[:], token[44:], token[5:]).Scan(&stored); err != nil || stored != 1 {
		t.Fatalf("stored: %d %v", stored, err)
	}
	res, m = call(t, s, c, "GET", "/api/me/keys", nil, nil)
	raw, _ := json.Marshal(m)
	if res.StatusCode != 200 || strings.Contains(string(raw), token[5:20]) || len(m["keys"].([]any)) != 1 {
		t.Fatalf("list: %d %s", res.StatusCode, raw)
	}

	// The key can't manage keys, nor use any session route.
	b := bare(s)
	bearer := map[string]string{"Authorization": "Bearer " + token}
	for _, rq := range [][2]string{{"GET", "/api/me/keys"}, {"POST", "/api/me/keys"}, {"DELETE", "/api/me/keys/" + id}, {"GET", "/api/me/prefs"}, {"GET", "/settings"}, {"GET", "/"}} {
		var body any
		if rq[0] == "POST" {
			body = map[string]any{"name": "minted", "scopes": []string{"library:write"}}
		}
		res, m := call(t, s, b, rq[0], rq[1], body, bearer)
		if res.StatusCode != 403 || m["error"] == nil {
			t.Errorf("key on %s %s: %d %v", rq[0], rq[1], res.StatusCode, m)
		}
	}
	// With the session cookie alongside, it's refused outright.
	if res, _ := call(t, s, c, "GET", "/api/me/keys", nil, bearer); res.StatusCode != 400 {
		t.Errorf("cookie and bearer: %d", res.StatusCode)
	}

	// Validation.
	for _, body := range []map[string]any{
		{"name": "", "scopes": []string{"library:write"}},
		{"name": "x", "scopes": []string{}},
		{"name": "x", "scopes": []string{"admin"}},
		{"name": "x", "scopes": []string{"library:write"}, "expiresIn": -5},
	} {
		if res, m := call(t, s, c, "POST", "/api/me/keys", body, nil); res.StatusCode != 422 {
			t.Errorf("create %v: %d %v", body, res.StatusCode, m)
		}
	}
	if res, _ := call(t, s, c, "POST", "/api/me/keys", map[string]any{"name": "x", "scopes": []string{"library:write"}, "role": "admin"}, nil); res.StatusCode != 400 {
		t.Errorf("unknown field: %d", res.StatusCode)
	}

	// Someone else can't revoke it.
	bob := s.CreateUser(t, "bob", auth.RoleUser)
	if res, _ := call(t, s, s.SignIn(t, bob.ID), "DELETE", "/api/me/keys/"+id, nil, nil); res.StatusCode != 404 {
		t.Errorf("bob revokes ann's key: %d", res.StatusCode)
	}
	if res, _ := call(t, s, c, "DELETE", "/api/me/keys/"+id, nil, nil); res.StatusCode != 204 {
		t.Fatalf("revoke: %d", res.StatusCode)
	}
	if res, _ := call(t, s, c, "DELETE", "/api/me/keys/"+id, nil, nil); res.StatusCode != 204 {
		t.Errorf("revoke again: %d", res.StatusCode)
	}
	if res, _ := call(t, s, b, "GET", "/api/me/keys", nil, bearer); res.StatusCode != 401 {
		t.Errorf("revoked key: %d", res.StatusCode)
	}
	if _, m := call(t, s, c, "GET", "/api/me/keys", nil, nil); len(m["keys"].([]any)) != 0 {
		t.Errorf("revoked key still listed: %v", m)
	}

	// Audited: create and revoke, with the actor.
	for _, a := range []string{"key.create", "key.revoke"} {
		var n int
		if err := s.App.DB.R.QueryRow(`SELECT count(*) FROM audit_log WHERE action = ? AND target = ? AND actor_user_id = ?`, a, "key:"+id, ann.ID).Scan(&n); err != nil || n != 1 {
			t.Errorf("%s audited %d times (%v)", a, n, err)
		}
	}
}

// Ported from snap's redteam H1 and IDOR sweeps: a key holding every scope
// is refused (403) on every route that is not declared with web.Scope,
// whatever the method and path. No such route may answer it with success
// or a redirect, or run as the key's owner.
func TestRedteamKeyOnEveryOtherRoute(t *testing.T) {
	s := testutil.NewServer(t, testutil.Env("DEV_WS_PROXY", "http://127.0.0.1:1"))
	root := s.CreateUser(t, "root", auth.RoleAdmin)
	c := s.SignIn(t, root.ID)
	_, m := call(t, s, c, "POST", "/api/me/keys", map[string]any{"name": "all", "scopes": []string{"library:write", "library:read"}}, nil)
	token := m["token"].(string)
	b := bare(s)
	param := regexp.MustCompile(`\{[^}]+\}`)
	n := 0
	for _, r := range s.App.Routes() {
		if r.Scope != "" {
			continue
		}
		method, path, ok := strings.Cut(r.Pattern, " ")
		if !ok {
			method, path = "GET", r.Pattern
		}
		path = strings.ReplaceAll(path, "{$}", "")
		path = param.ReplaceAllStringFunc(path, func(p string) string {
			if strings.HasSuffix(p, "...}") {
				return "x/y"
			}
			return root.ID // a real id: the owner's own account
		})
		if strings.HasSuffix(path, "/") {
			path += "x"
		}
		var body any
		if method != "GET" && method != "HEAD" {
			body = map[string]any{}
		}
		res, m := call(t, s, b, method, path, body, map[string]string{"Authorization": "Bearer " + token})
		if res.StatusCode != http.StatusForbidden || m["error"] != "API keys can't use this route." {
			t.Errorf("%s (%s %s): %d %v", r.Pattern, method, path, res.StatusCode, m)
		}
		n++
	}
	if n < 40 {
		t.Errorf("only %d routes swept", n)
	}
	// The admin's key is not an admin anywhere.
	for _, r := range s.App.Routes() {
		if r.Access == web.AccessAdmin && r.Scope != "" {
			t.Errorf("%s is an admin route with a scope", r.Pattern)
		}
	}
}

// A password reset leaves the user's keys working (migration 0801); only
// disabling the account or revoking the key ends one.
func TestPasswordResetKeepsKeys(t *testing.T) {
	s := testutil.NewServer(t)
	ann := s.CreateUser(t, "ann", auth.RoleUser)
	c := s.SignIn(t, ann.ID)
	_, m := call(t, s, c, "POST", "/api/me/keys", map[string]any{"name": "k", "scopes": []string{"library:write"}}, nil)
	token := m["token"].(string)
	b := bare(s)
	bearer := map[string]string{"Authorization": "Bearer " + token}
	// Before: valid (403 on a route without a scope, not 401).
	if res, _ := call(t, s, b, "GET", "/api/me/keys", nil, bearer); res.StatusCode != 403 {
		t.Fatalf("before: %d", res.StatusCode)
	}
	time.Sleep(5 * time.Millisecond) // updated_at changes, as a real reset does
	if err := s.App.Accounts.Store().ResetPassword(t.Context(), ann.ID, "$argon2id$v=19$m=1,t=1,p=1$c2FsdA$aGFzaA", false, accounts.AuditEntry{}); err != nil {
		t.Fatal(err)
	}
	if res, _ := call(t, s, b, "GET", "/api/me/keys", nil, bearer); res.StatusCode != 403 {
		t.Fatalf("after a password reset: %d (want 403: the key still authenticates)", res.StatusCode)
	}
}
