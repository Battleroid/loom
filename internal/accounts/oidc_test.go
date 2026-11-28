package accounts_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/auth/oidctest"
	"github.com/Battleroid/loom/internal/testutil"
)

func ssoServer(t *testing.T, opts ...testutil.Option) (*testutil.Server, *oidctest.Provider) {
	t.Helper()
	p := oidctest.New(t)
	base := []testutil.Option{
		testutil.OIDCClient(p.Client()),
		testutil.Env("OIDC_ISSUER", p.URL),
		testutil.Env("OIDC_CLIENT_ID", p.ClientID),
		testutil.Env("OIDC_CLIENT_SECRET", p.ClientSecret),
		testutil.Env("OIDC_NAME", "Gitea"),
	}
	return testutil.NewServer(t, append(base, opts...)...), p
}

// ssoFlow follows start -> provider -> callback and returns the callback's answer.
func (b *browser) ssoFlow(start string) (*response, string) {
	b.t.Helper()
	res, _ := b.get(start)
	if res.StatusCode != http.StatusFound {
		b.t.Fatalf("start: %d", res.StatusCode)
	}
	authz := res.Header.Get("Location")
	q := mustParse(b.t, authz).Query()
	if q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || q.Get("nonce") == "" || q.Get("state") == "" {
		b.t.Fatalf("authorize request lacks PKCE/nonce/state: %s", authz)
	}
	if scope := q.Get("scope"); scope != "openid profile email groups" {
		b.t.Errorf("scope %q", scope)
	}
	res, _ = b.getURL(authz)
	if res.StatusCode != http.StatusFound {
		b.t.Fatalf("authorize: %d", res.StatusCode)
	}
	return b.getURL(res.Header.Get("Location"))
}

// authorize runs start and the provider step only, returning the callback URL.
func (b *browser) authorize(start string) string {
	b.t.Helper()
	res, _ := b.get(start)
	res, _ = b.getURL(res.Header.Get("Location"))
	return res.Header.Get("Location")
}

func mustParse(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func identities(t *testing.T, s *testutil.Server, username string) []accounts.Identity {
	t.Helper()
	u, err := s.App.Accounts.Store().UserByUsername(context.Background(), username)
	if err != nil {
		t.Fatalf("%s: %v", username, err)
	}
	ids, err := s.App.Accounts.Store().Identities(context.Background(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	return ids
}

func TestSSOProvisionAndReturn(t *testing.T) {
	s, p := ssoServer(t)
	setupDone(t, s)
	p.SetUser(oidctest.User{Subject: "42", PreferredUsername: "gina", Email: "gina@example.com", EmailVerified: true, Groups: []string{"staff"}})
	b := newBrowser(t, s)

	if _, body := b.get("/login"); !strings.Contains(body, "data-oidc-start") || !strings.Contains(body, "Sign in with Gitea") {
		t.Fatal("no SSO button")
	}
	res, _ := b.ssoFlow("/auth/oidc/start?next=/b/abc")
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/b/abc" {
		t.Fatalf("callback: %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	if b.whoami() != "gina" {
		t.Fatal("not signed in as the provisioned user")
	}
	if b.cookie("__Host-loom_oidc") != "" {
		t.Error("state cookie not cleared")
	}
	ids := identities(t, s, "gina")
	if len(ids) != 1 || ids[0].Provider != p.URL || ids[0].Subject != "42" || strings.Join(ids[0].Groups, ",") != "staff" {
		t.Fatalf("identity %+v", ids)
	}
	u, _ := s.App.Accounts.Store().UserByUsername(context.Background(), "gina")
	if u.Email != "gina@example.com" || u.EmailVerifiedAt == nil || u.HasPassword() || u.Role != auth.RoleUser {
		t.Errorf("provisioned user %+v", u)
	}

	// Same subject again: same account, even if the provider username changed.
	p.SetUser(oidctest.User{Subject: "42", PreferredUsername: "gina-renamed", Email: "gina@example.com", EmailVerified: true})
	b2 := newBrowser(t, s)
	if res, _ := b2.ssoFlow("/auth/oidc/start"); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("second sign-in: %d", res.StatusCode)
	}
	if b2.whoami() != "gina" {
		t.Error("second sign-in did not reach the same account")
	}
	if n, _ := s.App.Accounts.Store().CountUsers(context.Background()); n != 2 {
		t.Errorf("%d users", n)
	}
	if ids := identities(t, s, "gina"); ids[0].Username != "gina-renamed" || len(ids[0].Groups) != 0 {
		t.Errorf("identity not refreshed: %+v", ids[0])
	}
}

func TestSSOGiteaIssuerWithSlash(t *testing.T) {
	p := oidctest.New(t)
	p.IssuerSlash = true
	s := testutil.NewServer(t, testutil.OIDCClient(p.Client()), testutil.Env("OIDC_ISSUER", p.URL+"/"),
		testutil.Env("OIDC_CLIENT_ID", p.ClientID), testutil.Env("OIDC_CLIENT_SECRET", p.ClientSecret))
	setupDone(t, s)
	b := newBrowser(t, s)
	if res, _ := b.ssoFlow("/auth/oidc/start"); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("callback: %d", res.StatusCode)
	}
	if b.whoami() != "ann" {
		t.Error("not signed in")
	}
}

func TestSSONeverMergesLocalAccounts(t *testing.T) {
	t.Run("same username", func(t *testing.T) {
		s, p := ssoServer(t)
		s.CreateUser(t, "ann", auth.RoleUser)
		p.SetUser(oidctest.User{Subject: "9", PreferredUsername: "ann", Email: "ann@sso.example", EmailVerified: true})
		b := newBrowser(t, s)
		b.ssoFlow("/auth/oidc/start")
		if got := b.whoami(); got != "ann-2" {
			t.Fatalf("signed in as %q", got)
		}
		if ids := identities(t, s, "ann"); len(ids) != 0 {
			t.Error("local account got an identity")
		}
	})
	t.Run("same verified email, linking off (default)", func(t *testing.T) {
		s, p := ssoServer(t)
		createUser(t, s, "local", "shared@example.com", auth.RoleUser)
		p.SetUser(oidctest.User{Subject: "10", PreferredUsername: "remote", Email: "shared@example.com", EmailVerified: true})
		b := newBrowser(t, s)
		b.ssoFlow("/auth/oidc/start")
		if got := b.whoami(); got != "remote" {
			t.Fatalf("signed in as %q", got)
		}
		if ids := identities(t, s, "local"); len(ids) != 0 {
			t.Error("linked by email although LOOM_OIDC_LINK_BY_EMAIL is off")
		}
		u, _ := s.App.Accounts.Store().UserByUsername(context.Background(), "remote")
		if u.Email != "" {
			t.Errorf("new account took an address in use: %q", u.Email)
		}
	})
	t.Run("same verified email, linking on", func(t *testing.T) {
		s, p := ssoServer(t, testutil.Env("OIDC_LINK_BY_EMAIL", "true"))
		// An account with a password is never linked by email.
		createUser(t, s, "withpw", "pw@example.com", auth.RoleUser)
		p.SetUser(oidctest.User{Subject: "9", PreferredUsername: "remote9", Email: "pw@example.com", EmailVerified: true})
		res, body := newBrowser(t, s).ssoFlow("/auth/oidc/start")
		if res.StatusCode != http.StatusConflict || !strings.Contains(body, "has a password") {
			t.Fatalf("password account: %d", res.StatusCode)
		}
		if ids := identities(t, s, "withpw"); len(ids) != 0 {
			t.Fatal("linked to an account with a password")
		}
		// One without (made by an admin, address vouched for) is.
		if _, err := s.App.Accounts.Store().CreateUser(context.Background(), accounts.NewUser{
			Username: "local", Email: "shared@example.com", EmailVerified: true, Role: auth.RoleUser,
		}, accounts.AuditEntry{}); err != nil {
			t.Fatal(err)
		}
		p.SetUser(oidctest.User{Subject: "10", PreferredUsername: "remote", Email: "shared@example.com", EmailVerified: true})
		b := newBrowser(t, s)
		b.ssoFlow("/auth/oidc/start")
		if got := b.whoami(); got != "local" {
			t.Fatalf("signed in as %q", got)
		}
		if countAudit(t, s, "sso.link") != 1 {
			t.Error("link not audited")
		}
		// An unverified provider address never links.
		p.SetUser(oidctest.User{Subject: "11", PreferredUsername: "third", Email: "shared@example.com", EmailVerified: false})
		c := newBrowser(t, s)
		c.ssoFlow("/auth/oidc/start")
		if got := c.whoami(); got != "third" {
			t.Errorf("unverified email linked: signed in as %q", got)
		}
	})
}

func TestSSOAllowedGroups(t *testing.T) {
	s, p := ssoServer(t, testutil.Env("OIDC_ALLOWED_GROUPS", "family,friends:core"))
	setupDone(t, s)
	p.SetUser(oidctest.User{Subject: "1", PreferredUsername: "out", Groups: []string{"friends"}})
	b := newBrowser(t, s)
	res, body := b.ssoFlow("/auth/oidc/start")
	if res.StatusCode != http.StatusForbidden || !strings.Contains(body, "not in a group") {
		t.Fatalf("outsider: %d", res.StatusCode)
	}
	if n, _ := s.App.Accounts.Store().CountUsers(context.Background()); n != 1 {
		t.Error("outsider provisioned")
	}
	p.SetUser(oidctest.User{Subject: "2", PreferredUsername: "in", Groups: []string{"friends:core"}})
	if res, _ := b.ssoFlow("/auth/oidc/start"); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("member: %d", res.StatusCode)
	}
	// Removed from the groups: refused, and the session from before ends.
	p.SetUser(oidctest.User{Subject: "2", PreferredUsername: "in", Groups: []string{"friends"}})
	if res, _ := newBrowser(t, s).ssoFlow("/auth/oidc/start"); res.StatusCode != http.StatusForbidden {
		t.Fatalf("former member: %d", res.StatusCode)
	}
	if b.whoami() != "" {
		t.Error("session survived leaving the allowed groups")
	}
}

func TestSSOAdminMapping(t *testing.T) {
	t.Run("groups, from userinfo", func(t *testing.T) {
		s, p := ssoServer(t, testutil.Env("OIDC_ADMIN_GROUPS", "ops"))
		s.CreateUser(t, "root", auth.RoleAdmin) // so the mapping never removes the last admin
		p.SetUser(oidctest.User{Subject: "5", PreferredUsername: "op", Groups: []string{"ops"}})
		b := newBrowser(t, s)
		b.ssoFlow("/auth/oidc/start")
		if u, _ := s.App.Accounts.Store().UserByUsername(context.Background(), "op"); u.Role != auth.RoleAdmin {
			t.Fatalf("not promoted: %s", u.Role)
		}
		// Removed from the group: demoted at the next sign-in, and the
		// sessions from before end.
		p.SetUser(oidctest.User{Subject: "5", PreferredUsername: "op", Groups: []string{"dev"}})
		c := newBrowser(t, s)
		c.ssoFlow("/auth/oidc/start")
		if u, _ := s.App.Accounts.Store().UserByUsername(context.Background(), "op"); u.Role != auth.RoleUser {
			t.Errorf("not demoted: %s", u.Role)
		}
		if b.whoami() != "" {
			t.Error("the session from before the demotion survived")
		}
		if c.whoami() != "op" {
			t.Error("the new session was ended too")
		}
		if n := countAudit(t, s, "user.role_change"); n != 1 { // provisioning as admin is not a change; the demotion is
			t.Errorf("role changes audited %d times", n)
		}
	})
	t.Run("groups in the ID token; last admin kept", func(t *testing.T) {
		s, p := ssoServer(t, testutil.Env("OIDC_ADMIN_GROUPS", "ops"))
		setupDone(t, s)
		p.GroupsInIDToken = true
		p.SetUser(oidctest.User{Subject: "77", PreferredUsername: "boss", Groups: []string{"ops"}})
		newBrowser(t, s).ssoFlow("/auth/oidc/start")
		u, _ := s.App.Accounts.Store().UserByUsername(context.Background(), "boss")
		if u.Role != auth.RoleAdmin {
			t.Fatalf("role %s", u.Role)
		}
		p.SetUser(oidctest.User{Subject: "77", PreferredUsername: "boss", Groups: []string{}})
		newBrowser(t, s).ssoFlow("/auth/oidc/start")
		if u, _ := s.App.Accounts.Store().UserByUsername(context.Background(), "boss"); u.Role != auth.RoleAdmin {
			t.Error("the last admin was demoted")
		}
	})
	t.Run("no mapping leaves roles alone", func(t *testing.T) {
		s, p := ssoServer(t)
		setupDone(t, s)
		p.SetUser(oidctest.User{Subject: "8", PreferredUsername: "kept"})
		newBrowser(t, s).ssoFlow("/auth/oidc/start")
		u, _ := s.App.Accounts.Store().UserByUsername(context.Background(), "kept")
		_ = s.App.Accounts.Store().SetRole(context.Background(), u.ID, auth.RoleAdmin, accounts.CLIActor())
		newBrowser(t, s).ssoFlow("/auth/oidc/start")
		u, _ = s.App.Accounts.Store().UserByUsername(context.Background(), "kept")
		if u.Role != auth.RoleAdmin {
			t.Error("role changed without a mapping")
		}
	})
}

func TestSSOWithoutAutoProvision(t *testing.T) {
	s, p := ssoServer(t, testutil.Env("OIDC_AUTO_PROVISION", "false"))
	p.SetUser(oidctest.User{Subject: "3", PreferredUsername: "carol"})
	res, body := newBrowser(t, s).ssoFlow("/auth/oidc/start")
	if res.StatusCode != http.StatusForbidden || !strings.Contains(body, "Ask an admin") {
		t.Fatalf("without an account: %d", res.StatusCode)
	}
	if n, _ := s.App.Accounts.Store().CountUsers(context.Background()); n != 0 {
		t.Error("provisioned anyway")
	}
}

func TestSSORejectsForgedResponses(t *testing.T) {
	s, p := ssoServer(t)
	t.Run("state mismatch", func(t *testing.T) {
		b := newBrowser(t, s)
		cb := mustParse(t, b.authorize("/auth/oidc/start"))
		q := cb.Query()
		q.Set("state", "forged")
		cb.RawQuery = q.Encode()
		if res, _ := b.getURL(cb.String()); res.StatusCode != http.StatusBadRequest {
			t.Errorf("forged state: %d", res.StatusCode)
		}
	})
	t.Run("no state cookie", func(t *testing.T) {
		b := newBrowser(t, s)
		cb := b.authorize("/auth/oidc/start")
		if res, _ := newBrowser(t, s).getURL(cb); res.StatusCode != http.StatusBadRequest {
			t.Errorf("callback in another browser: %d", res.StatusCode)
		}
	})
	t.Run("tampered state cookie", func(t *testing.T) {
		b := newBrowser(t, s)
		cb := b.authorize("/auth/oidc/start")
		u, _ := url.Parse(s.URL)
		v := b.cookie("__Host-loom_oidc")
		b.c.Jar.SetCookies(u, []*http.Cookie{{Name: "__Host-loom_oidc", Value: "x" + v[1:], Path: "/", Secure: true}})
		if res, _ := b.getURL(cb); res.StatusCode != http.StatusBadRequest {
			t.Errorf("tampered cookie: %d", res.StatusCode)
		}
	})
	t.Run("nonce mismatch", func(t *testing.T) {
		p.NonceOverride = "replayed-nonce"
		defer func() { p.NonceOverride = "" }()
		b := newBrowser(t, s)
		if res, _ := b.ssoFlow("/auth/oidc/start"); res.StatusCode != http.StatusBadGateway {
			t.Errorf("wrong nonce: %d", res.StatusCode)
		}
		if b.whoami() != "" {
			t.Error("signed in with a wrong nonce")
		}
	})
	t.Run("code from another flow (PKCE)", func(t *testing.T) {
		b := newBrowser(t, s)
		cb1 := mustParse(t, b.authorize("/auth/oidc/start"))
		cb2 := mustParse(t, b.authorize("/auth/oidc/start")) // replaces the state cookie
		q := cb2.Query()
		q.Set("code", cb1.Query().Get("code"))
		cb2.RawQuery = q.Encode()
		before := p.Tokens
		if res, _ := b.getURL(cb2.String()); res.StatusCode != http.StatusBadGateway {
			t.Errorf("mismatched verifier: %d", res.StatusCode)
		}
		if p.Tokens != before || b.whoami() != "" {
			t.Error("exchange succeeded without the matching verifier")
		}
	})
	t.Run("provider error", func(t *testing.T) {
		b := newBrowser(t, s)
		cb := mustParse(t, b.authorize("/auth/oidc/start"))
		q := cb.Query()
		q.Del("code")
		q.Set("error", "access_denied")
		cb.RawQuery = q.Encode()
		if res, body := b.getURL(cb.String()); res.StatusCode != http.StatusForbidden || !strings.Contains(body, "cancelled") {
			t.Errorf("access denied: %d", res.StatusCode)
		}
	})
}

func TestSSOProviderDown(t *testing.T) {
	// The server boots with an unreachable issuer and answers 503 until it is back.
	p := oidctest.New(t)
	s := testutil.NewServer(t, testutil.OIDCClient(p.Client()), testutil.Env("OIDC_ISSUER", "https://127.0.0.1:1"),
		testutil.Env("OIDC_CLIENT_ID", "x"), testutil.Env("OIDC_CLIENT_SECRET", "y"))
	b := newBrowser(t, s)
	if res, body := b.get("/auth/oidc/start"); res.StatusCode != http.StatusServiceUnavailable || !strings.Contains(body, "not reachable") {
		t.Errorf("start with the provider down: %d", res.StatusCode)
	}
	if res, _ := b.get("/login"); res.StatusCode != http.StatusOK {
		t.Errorf("login page: %d", res.StatusCode)
	}
}

func TestSSODisabled(t *testing.T) {
	s := testutil.NewServer(t)
	b := newBrowser(t, s)
	for _, path := range []string{"/auth/oidc/start", "/auth/oidc/callback?code=x&state=y"} {
		if res, _ := b.get(path); res.StatusCode != http.StatusNotFound {
			t.Errorf("%s without SSO: %d", path, res.StatusCode)
		}
	}
}

// setupDone closes first-run setup with a plain account, as an operator
// would before anyone signs in with SSO (which never takes the first account
// while setup is pending).
func setupDone(t *testing.T, s *testutil.Server) {
	t.Helper()
	s.CreateUser(t, "first", auth.RoleUser)
}
