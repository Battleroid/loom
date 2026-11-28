package keys

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/clientip"
	"github.com/Battleroid/loom/internal/db"
	"github.com/Battleroid/loom/internal/web"
)

type testEnv struct {
	t     *testing.T
	s     *Service
	db    *db.DB
	clock time.Time
	cmps  int
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "loom.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if _, err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	e := &testEnv{t: t, db: d, clock: time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)}
	e.s = New(Deps{DB: d, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Errors: &web.ErrorPages{}, Now: func() time.Time { return e.clock }})
	e.s.cmp = func(want []byte, tok string) bool { e.cmps++; return matchHash(want, tok) }
	return e
}

func (e *testEnv) user(id, name string, role auth.Role) {
	e.t.Helper()
	if _, err := e.db.W.Exec(`INSERT INTO users (id, username, role, password_hash, created_at, updated_at) VALUES (?, ?, ?, 'x', 1, 1)`, id, name, string(role)); err != nil {
		e.t.Fatal(err)
	}
}

func (e *testEnv) key(uid string, nk NewKey) (string, *Key) {
	e.t.Helper()
	if nk.Name == "" {
		nk.Name = "test"
	}
	if nk.Scopes == nil {
		nk.Scopes = []auth.Scope{auth.ScopeLibraryWrite}
	}
	tok, k, err := e.s.store.Create(context.Background(), uid, nk, accounts.AuditEntry{})
	if err != nil {
		e.t.Fatal(err)
	}
	return tok, k
}

// verify runs VerifyBearer for a request from remote, through the client
// address middleware.
func (e *testEnv) verify(token, remote string) (*auth.Principal, error) {
	var (
		p   *auth.Principal
		err error
	)
	h := clientip.Resolver{}.Middleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		p, err = e.s.VerifyBearer(r, token)
	}))
	r := httptest.NewRequest(http.MethodGet, "/api/library/items", nil)
	r.RemoteAddr = remote
	h.ServeHTTP(httptest.NewRecorder(), r)
	return p, err
}

const ann = "aaaaaaaaaaaaaaaa"
const bob = "bbbbbbbbbbbbbbbb"

func TestVerifyBearer(t *testing.T) {
	e := newTestEnv(t)
	e.user(ann, "ann", auth.RoleAdmin)
	e.user(bob, "bob", auth.RoleUser)
	ctx := context.Background()

	good, k := e.key(ann, NewKey{Scopes: []auth.Scope{auth.ScopeLibraryWrite}})
	p, err := e.verify(good, "198.51.100.7:4000")
	if err != nil {
		t.Fatal(err)
	}
	if p.UserID != ann || p.Username != "ann" || p.KeyID != k.ID || !p.ViaKey() || p.SessionID != "" {
		t.Fatalf("principal %+v", p)
	}
	// An admin's key is not an admin, and holds only its own scopes.
	if p.Role != auth.RoleUser || p.IsAdmin() {
		t.Errorf("admin's key: role %v admin %v", p.Role, p.IsAdmin())
	}
	if !p.Can(auth.ScopeLibraryWrite) || p.Can(auth.ScopeLibraryRead) || p.Can("admin") {
		t.Errorf("scopes %v", p.Scopes)
	}

	revoked, rk := e.key(ann, NewKey{})
	if err := e.s.store.Revoke(ctx, ann, rk.ID, accounts.AuditEntry{}); err != nil {
		t.Fatal(err)
	}
	past := e.clock.Add(-time.Minute)
	expired, _ := e.key(ann, NewKey{ExpiresAt: &past})
	soon := e.clock.Add(time.Hour)
	expiring, _ := e.key(ann, NewKey{ExpiresAt: &soon})
	bobs, _ := e.key(bob, NewKey{})
	unknown, _ := newToken()

	cases := []struct {
		name     string
		token    string
		ok       bool
		compares int // hash comparisons expected
	}{
		{"valid", good, true, 1},
		{"not expired yet", expiring, true, 1},
		{"other user", bobs, true, 1},
		{"unknown", unknown, false, 1}, // compared against the dummy hash: same work
		{"one character off", flipAt(good, 20), false, 1},
		{"revoked", revoked, false, 1},
		{"expired", expired, false, 1},
		{"garbage", "loom_nope", false, 0}, // malformed: refused before any lookup
		{"empty", "", false, 0},
		{"too long", good + "A", false, 0},
	}
	for _, c := range cases {
		before := e.cmps
		_, err := e.verify(c.token, "198.51.100.7:4000")
		if c.ok != (err == nil) || (err != nil && !errors.Is(err, auth.ErrInvalidCredentials)) {
			t.Errorf("%s: err %v, want ok=%v", c.name, err, c.ok)
		}
		if got := e.cmps - before; got != c.compares {
			t.Errorf("%s: %d hash comparisons, want %d", c.name, got, c.compares)
		}
	}

	// The key stops working when it expires, without any write.
	e.clock = soon
	if _, err := e.verify(expiring, "198.51.100.7:4000"); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Errorf("expired at its time: %v", err)
	}
	e.clock = soon.Add(-time.Hour)

	// A disabled owner loses every key (a trigger revokes them), and they
	// stay revoked when the account comes back.
	if _, err := e.db.W.Exec(`UPDATE users SET status = 'disabled' WHERE id = ?`, bob); err != nil {
		t.Fatal(err)
	}
	if _, err := e.verify(bobs, "192.0.2.44:1"); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Errorf("disabled owner: %v", err)
	}
	if _, err := e.db.W.Exec(`UPDATE users SET status = 'active' WHERE id = ?`, bob); err != nil {
		t.Fatal(err)
	}
	if _, err := e.verify(bobs, "192.0.2.44:1"); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Errorf("re-enabled owner's old key: %v", err)
	}
}

// Ported from snap's "keys survived sign out everywhere": a new password
// ends every key, as it ends every session; a rehash at sign-in does not.
func TestPasswordChangeRevokesKeys(t *testing.T) {
	e := newTestEnv(t)
	e.user(ann, "ann", auth.RoleUser)
	tok, _ := e.key(ann, NewKey{})
	tok2, _ := e.key(ann, NewKey{Name: "two"})
	// Rehash: same updated_at.
	if _, err := e.db.W.Exec(`UPDATE users SET password_hash = 'rehashed' WHERE id = ?`, ann); err != nil {
		t.Fatal(err)
	}
	if _, err := e.verify(tok, "198.51.100.7:1"); err != nil {
		t.Fatalf("after a rehash: %v", err)
	}
	if _, err := e.db.W.Exec(`UPDATE users SET password_hash = 'new', updated_at = 2 WHERE id = ?`, ann); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{tok, tok2} {
		if _, err := e.verify(k, "198.51.100.7:1"); !errors.Is(err, auth.ErrInvalidCredentials) {
			t.Errorf("after a password change: %v", err)
		}
	}
	var n int
	var details string
	if err := e.db.R.QueryRow(`SELECT count(*), max(details) FROM audit_log WHERE action = 'key.revoke_all' AND target = ?`, "user:"+ann).Scan(&n, &details); err != nil {
		t.Fatal(err)
	}
	if n != 1 || !strings.Contains(details, `"reason":"password"`) || !strings.Contains(details, `"keys":2`) {
		t.Errorf("audit: %d %s", n, details)
	}
	// No live keys left: a second change writes no audit row.
	if _, err := e.db.W.Exec(`UPDATE users SET password_hash = 'newer', updated_at = 3 WHERE id = ?`, ann); err != nil {
		t.Fatal(err)
	}
	if err := e.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'key.revoke_all'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("second change audited: %d %v", n, err)
	}
}

func TestLastUseIsBatchedAndAuditedHourly(t *testing.T) {
	e := newTestEnv(t)
	e.user(ann, "ann", auth.RoleUser)
	ctx := context.Background()
	tok, k := e.key(ann, NewKey{})
	for range 5 {
		if _, err := e.verify(tok, "198.51.100.7:1"); err != nil {
			t.Fatal(err)
		}
	}
	// Nothing written yet, but List already shows the use.
	var used *int64
	if err := e.db.R.QueryRow(`SELECT last_used_at FROM api_keys WHERE id = ?`, k.ID).Scan(&used); err != nil || used != nil {
		t.Fatalf("written before flush: %v %v", used, err)
	}
	list, _ := e.s.store.List(ctx, ann)
	if len(list) != 1 || list[0].LastUsedAt == nil || !list[0].LastUsedAt.Equal(e.clock) || list[0].LastUsedIP != "198.51.100.7" {
		t.Fatalf("list before flush: %+v", list[0])
	}
	if e.s.store.pendingCount() != 1 {
		t.Fatalf("pending %d", e.s.store.pendingCount())
	}
	if err := e.s.store.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	countUse := func() int {
		var n int
		if err := e.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'key.use' AND target = ? AND actor_user_id = ?`, "key:"+k.ID, ann).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := countUse(); n != 1 {
		t.Fatalf("key.use rows after the first flush: %d", n)
	}
	// Within the hour: last use moves on, no new audit row, across flushes
	// and across a restart (a new store reads use_audited_at).
	e.clock = e.clock.Add(30 * time.Minute)
	e.s.store = NewStore(e.db, func() time.Time { return e.clock })
	if _, err := e.verify(tok, "198.51.100.8:1"); err != nil {
		t.Fatal(err)
	}
	if err := e.s.store.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if n := countUse(); n != 1 {
		t.Fatalf("key.use rows within the hour: %d", n)
	}
	got, _ := e.s.store.Get(ctx, ann, k.ID)
	if got.LastUsedAt == nil || !got.LastUsedAt.Equal(e.clock) || got.LastUsedIP != "198.51.100.8" {
		t.Fatalf("last use after flush: %v %q", got.LastUsedAt, got.LastUsedIP)
	}
	// An hour after the audited use: one more.
	e.clock = e.clock.Add(31 * time.Minute)
	for range 3 {
		if _, err := e.verify(tok, "198.51.100.8:1"); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.s.store.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if n := countUse(); n != 2 {
		t.Fatalf("key.use rows after an hour: %d", n)
	}
}

func TestRateLimits(t *testing.T) {
	e := newTestEnv(t)
	e.user(ann, "ann", auth.RoleUser)
	tok, _ := e.key(ann, NewKey{})
	other, _ := e.key(ann, NewKey{Name: "other"})
	for i := range KeyRate {
		if _, err := e.verify(tok, "198.51.100.7:1"); err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
	}
	_, err := e.verify(tok, "198.51.100.7:1")
	var rl *auth.RateLimitError
	if !errors.As(err, &rl) || rl.BadTokens || rl.Wait <= 0 {
		t.Fatalf("over the key budget: %v", err)
	}
	// Per key: another key of the same owner, from the same address, is fine.
	if _, err := e.verify(other, "198.51.100.7:1"); err != nil {
		t.Fatalf("other key: %v", err)
	}
	// The budget refills.
	e.clock = e.clock.Add(time.Second)
	if _, err := e.verify(tok, "198.51.100.7:1"); err != nil {
		t.Fatalf("after a second: %v", err)
	}

	// Bad tokens are limited per address, and past the limit even a good
	// key from there is refused before any lookup; other addresses are not.
	bad, _ := newToken()
	for i := range BadTokenRate {
		if _, err := e.verify(bad, "203.0.113.9:1"); !errors.Is(err, auth.ErrInvalidCredentials) {
			t.Fatalf("bad token %d: %v", i, err)
		}
	}
	before := e.cmps
	if _, err := e.verify(other, "203.0.113.9:1"); !errors.As(err, &rl) || !rl.BadTokens {
		t.Fatalf("good key after bad ones: %v", err)
	}
	if e.cmps != before {
		t.Error("a limited address still reached the lookup")
	}
	if _, err := e.verify(other, "203.0.113.10:1"); err != nil {
		t.Fatalf("another address: %v", err)
	}
	// Good keys don't spend the bad-token budget.
	for range BadTokenRate * 2 {
		if _, err := e.verify(other, "192.0.2.1:1"); err != nil && !errors.As(err, &rl) {
			t.Fatal(err)
		}
	}
	if _, err := e.verify(bad, "192.0.2.1:1"); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("first bad token after good ones: %v", err)
	}
}

func TestStoreCreateLimits(t *testing.T) {
	e := newTestEnv(t)
	e.user(ann, "ann", auth.RoleUser)
	ctx := context.Background()
	past := e.clock.Add(-time.Hour)
	e.key(ann, NewKey{ExpiresAt: &past}) // expired keys don't count
	for range MaxActiveKeys {
		e.key(ann, NewKey{})
	}
	if _, _, err := e.s.store.Create(ctx, ann, NewKey{Name: "one more", Scopes: []auth.Scope{auth.ScopeLibraryRead}}, accounts.AuditEntry{}); !errors.Is(err, ErrTooManyKeys) {
		t.Fatalf("over the cap: %v", err)
	}
	if _, _, err := e.s.store.Create(ctx, ann, NewKey{Name: "x", Scopes: []auth.Scope{"admin"}}, accounts.AuditEntry{}); err == nil {
		t.Fatal("unknown scope stored")
	}
	if _, _, err := e.s.store.Create(ctx, ann, NewKey{Name: "x"}, accounts.AuditEntry{}); err == nil {
		t.Fatal("no scopes stored")
	}
	// Another user's id never revokes, and reveals nothing.
	list, _ := e.s.store.List(ctx, ann)
	e.user(bob, "bob", auth.RoleUser)
	if err := e.s.store.Revoke(ctx, bob, list[0].ID, accounts.AuditEntry{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoke someone else's key: %v", err)
	}
	// A scope this build no longer knows is dropped on read, never granted.
	_, _ = e.db.W.Exec(`DELETE FROM api_keys`)
	tok, k := e.key(ann, NewKey{Name: "legacy"})
	_, _ = e.db.W.Exec(`UPDATE api_keys SET scopes = '["boards:write"]', revoked_at = NULL WHERE id = ?`, k.ID)
	if _, err := e.verify(tok, "198.51.100.7:1"); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("key with only unknown scopes: %v", err)
	}
}

func TestValidate(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	nk, err := Validate(createIn{Name: "  userscript ", Scopes: []string{"library:read", "library:write", "library:read"}, ExpiresIn: 3600}, now)
	if err != nil || nk.Name != "userscript" || len(nk.Scopes) != 2 || nk.Scopes[0] != auth.ScopeLibraryWrite || nk.ExpiresAt == nil || !nk.ExpiresAt.Equal(now.Add(time.Hour)) {
		t.Fatalf("valid: %+v %v", nk, err)
	}
	if nk, err := Validate(createIn{Name: "n", Scopes: []string{"library:write"}}, now); err != nil || nk.ExpiresAt != nil {
		t.Fatalf("never: %+v %v", nk, err)
	}
	for name, in := range map[string]createIn{
		"no name":     {Scopes: []string{"library:write"}},
		"blank name":  {Name: "   ", Scopes: []string{"library:write"}},
		"long name":   {Name: strings.Repeat("é", MaxNameLen+1), Scopes: []string{"library:write"}},
		"control":     {Name: "a\x00b", Scopes: []string{"library:write"}},
		"no scopes":   {Name: "n"},
		"admin scope": {Name: "n", Scopes: []string{"admin"}},
		"board scope": {Name: "n", Scopes: []string{"library:write", "boards:write"}},
		"negative":    {Name: "n", Scopes: []string{"library:write"}, ExpiresIn: -1},
		"too far":     {Name: "n", Scopes: []string{"library:write"}, ExpiresIn: int64(MaxExpiresIn/time.Second) + 1},
	} {
		var ae *web.APIError
		if _, err := Validate(in, now); !errors.As(err, &ae) || ae.Status != http.StatusUnprocessableEntity {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// flipAt changes the character at i to another base64url character.
func flipAt(tok string, i int) string {
	c := byte('A')
	if tok[i] == 'A' {
		c = 'B'
	}
	return tok[:i] + string(c) + tok[i+1:]
}

// Valid requests in flight together from one address never spend the
// invalid-key budget: only failures are charged.
func TestConcurrentValidRequestsPassTheBadTokenGate(t *testing.T) {
	e := newTestEnv(t)
	e.s.cmp = matchHash // the counting one is not safe across goroutines
	e.user(ann, "ann", auth.RoleUser)
	tok, _ := e.key(ann, NewKey{})
	const n = BadTokenRate * 2
	errs := make(chan error, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := e.verify(tok, "198.51.100.7:1")
			errs <- err
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("a concurrent valid request: %v", err)
		}
	}
}
