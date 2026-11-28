package accounts_test

import (
	"bytes"
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/auth/oidctest"
	"github.com/Battleroid/loom/internal/testutil"
)

// loginFrom signs in as if from addr (the server trusts the loopback proxy).
func (b *browser) loginFrom(addr, login, password string) int {
	b.t.Helper()
	res, _ := b.post("/login", url.Values{"username": {login}, "password": {password}}, func(r *http.Request) {
		r.Header.Set("X-Forwarded-For", addr)
	})
	return res.StatusCode
}

// A1: failures from one address can't lock the account out for another.
// The budget is per (account, address): username and email share it, a
// correct password from the locked address is still refused, and a name no
// account has runs out on exactly the same schedule (no enumeration).
func TestSecA1LoginLockoutPerAddress(t *testing.T) {
	s := testutil.NewServer(t, testutil.Env("TRUSTED_PROXIES", "127.0.0.1/32,::1/128"))
	createUser(t, s, "ann", "ann@example.com", auth.RoleUser)
	const attacker, victim = "203.0.113.7", "198.51.100.9"

	a := newBrowser(t, s)
	known := []int{}
	for range 6 {
		known = append(known, a.loginFrom(attacker, "ann", "not the password"))
	}
	if known[4] != http.StatusUnauthorized || known[5] != http.StatusTooManyRequests {
		t.Fatalf("attacker codes %v", known)
	}
	if st := a.loginFrom(attacker, "ann", pw); st != http.StatusTooManyRequests {
		t.Errorf("correct password from the locked address: %d", st)
	}
	if st := a.loginFrom(attacker, "ANN@example.com", pw); st != http.StatusTooManyRequests {
		t.Errorf("email from the locked address has its own budget: %d", st)
	}
	if st := newBrowser(t, s).loginFrom(victim, "ann", pw); st != http.StatusSeeOther {
		t.Fatalf("owner from another address: %d (locked out by a stranger)", st)
	}
	if st := newBrowser(t, s).loginFrom(victim, "ann@example.com", pw); st != http.StatusSeeOther {
		t.Errorf("owner by email from another address: %d", st)
	}
	if st := a.loginFrom(attacker, "ann", pw); st != http.StatusTooManyRequests {
		t.Errorf("the owner's success reset the attacker's budget: %d", st)
	}

	// An unknown name gives the same sequence from a fresh address.
	unknown := []int{}
	for range 6 {
		unknown = append(unknown, a.loginFrom("203.0.113.50", "nobody", "not the password"))
	}
	for i := range known {
		if known[i] != unknown[i] {
			t.Fatalf("known %v, unknown %v: the lockout tells them apart", known, unknown)
		}
	}
}

// A6: while /setup is pending (password sign-in on, no account yet), an SSO
// sign-in never creates the first account: that slot is the operator's.
// With password sign-in off there is no setup, and SSO still may.
func TestSecA6SSONeverTakesFirstAccount(t *testing.T) {
	s, p := ssoServer(t, testutil.Env("OIDC_ADMIN_GROUPS", "ops"))
	p.SetUser(oidctest.User{Subject: "1", PreferredUsername: "early", Email: "early@example.com", EmailVerified: true, Groups: []string{"ops"}})
	res, body := newBrowser(t, s).ssoFlow("/auth/oidc/start")
	if res.StatusCode != http.StatusForbidden || !strings.Contains(body, "set up") {
		t.Fatalf("SSO while setup is pending: %d", res.StatusCode)
	}
	if n, _ := s.App.Accounts.Store().CountUsers(context.Background()); n != 0 {
		t.Fatal("SSO created the first account before setup")
	}
	if _, ok, _ := s.App.Accounts.SetupURL(context.Background()); !ok {
		t.Error("setup closed")
	}
	// Once an account exists, provisioning works as before.
	s.CreateUser(t, "root", auth.RoleAdmin)
	if res, _ := newBrowser(t, s).ssoFlow("/auth/oidc/start"); res.StatusCode != http.StatusSeeOther {
		t.Errorf("SSO after setup: %d", res.StatusCode)
	}

	off, p2 := ssoServer(t, testutil.Env("PASSWORD_LOGIN", "false"), testutil.Env("OIDC_ADMIN_GROUPS", "ops"))
	p2.SetUser(oidctest.User{Subject: "2", PreferredUsername: "boss", Groups: []string{"ops"}})
	if res, _ := newBrowser(t, off).ssoFlow("/auth/oidc/start"); res.StatusCode != http.StatusSeeOther {
		t.Errorf("first SSO admin with password sign-in off: %d", res.StatusCode)
	}
}

// A6: the startup log warns when anyone the provider knows may provision.
func TestSecA6OpenProvisioningWarns(t *testing.T) {
	for _, c := range []struct {
		opts []testutil.Option
		warn bool
	}{
		{nil, true},
		{[]testutil.Option{testutil.Env("OIDC_ALLOWED_GROUPS", "family")}, false},
		{[]testutil.Option{testutil.Env("OIDC_AUTO_PROVISION", "false")}, false},
	} {
		var log syncBuffer
		ssoServer(t, append(c.opts, testutil.LogTo(&log))...)
		if got := strings.Contains(log.String(), "LOOM_OIDC_ALLOWED_GROUPS is empty"); got != c.warn {
			t.Errorf("%d options: warned %v", len(c.opts), got)
		}
	}
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// kickRecorder stands in for share.Kicker.
type kickRecorder struct {
	mu        sync.Mutex
	user, now []string
}

func (k *kickRecorder) User(_ context.Context, uid string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.user = append(k.user, uid)
}

func (k *kickRecorder) UserNow(_ context.Context, uid string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.now = append(k.now, uid)
}

func (k *kickRecorder) take() (user, now []string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	user, now, k.user, k.now = k.user, k.now, nil, nil
	return user, now
}

// A3: losing access through SSO closes the user's open boards at once (it
// used to wait for the socket's own end): leaving the allowed groups closes
// them (4003), a demotion makes them reconnect with the new role.
func TestSecA3SSOChangesKick(t *testing.T) {
	s, p := ssoServer(t, testutil.Env("OIDC_ALLOWED_GROUPS", "family"), testutil.Env("OIDC_ADMIN_GROUPS", "family:ops"))
	s.CreateUser(t, "root", auth.RoleAdmin)
	k := &kickRecorder{}
	s.App.Accounts.SetKicker(k)
	p.SetUser(oidctest.User{Subject: "5", PreferredUsername: "op", Groups: []string{"family", "family:ops"}})
	newBrowser(t, s).ssoFlow("/auth/oidc/start")
	op, _ := s.App.Accounts.Store().UserByUsername(context.Background(), "op")
	if u, n := k.take(); len(u)+len(n) != 0 {
		t.Errorf("a plain sign-in kicked: %v %v", u, n)
	}

	p.SetUser(oidctest.User{Subject: "5", PreferredUsername: "op", Groups: []string{"family"}})
	newBrowser(t, s).ssoFlow("/auth/oidc/start")
	if u, n := k.take(); len(u) != 0 || !slices.Equal(n, []string{op.ID}) {
		t.Errorf("demotion kicks: user %v, now %v", u, n)
	}

	p.SetUser(oidctest.User{Subject: "5", PreferredUsername: "op", Groups: []string{"strangers"}})
	if res, _ := newBrowser(t, s).ssoFlow("/auth/oidc/start"); res.StatusCode != http.StatusForbidden {
		t.Fatalf("former member: %d", res.StatusCode)
	}
	if u, n := k.take(); !slices.Equal(u, []string{op.ID}) || len(n) != 0 {
		t.Errorf("revoke kicks: user %v, now %v", u, n)
	}
}

// A3: signing out closes that user's sockets. With no session left they
// close for good (4003); with other sessions open, every board is told the
// user's role, so the signed-out browser can't get a new ticket and the
// others reconnect once.
func TestSecA3LogoutKicks(t *testing.T) {
	s := testutil.NewServer(t)
	createUser(t, s, "ann", "", auth.RoleUser)
	k := &kickRecorder{}
	s.App.Accounts.SetKicker(k)
	ann, _ := s.App.Accounts.Store().UserByUsername(context.Background(), "ann")
	a, b := newBrowser(t, s), newBrowser(t, s)
	a.login("ann", pw)
	b.login("ann", pw)
	a.post("/logout", nil)
	if u, n := k.take(); len(u) != 0 || !slices.Equal(n, []string{ann.ID}) {
		t.Errorf("logout with another session: user %v, now %v", u, n)
	}
	b.post("/logout", nil)
	if u, n := k.take(); !slices.Equal(u, []string{ann.ID}) || len(n) != 0 {
		t.Errorf("last logout: user %v, now %v", u, n)
	}
	newBrowser(t, s).post("/logout", nil)
	if u, n := k.take(); len(u)+len(n) != 0 {
		t.Errorf("anonymous logout kicked: %v %v", u, n)
	}
}
