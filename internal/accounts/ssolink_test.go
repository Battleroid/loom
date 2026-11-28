package accounts_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/auth/oidctest"
	"github.com/Battleroid/loom/internal/testutil"
)

// linkFlow starts a link from settings with proof and follows the provider
// back to the callback, returning the callback's answer.
func (b *browser) linkFlow(proof map[string]string) (*response, string) {
	b.t.Helper()
	st, body := b.json("POST", "/api/me/sso/link", proof)
	if st != http.StatusOK {
		b.t.Fatalf("link start: %d %s", st, body)
	}
	var out struct{ URL string }
	_ = json.Unmarshal([]byte(body), &out)
	res, _ := b.getURL(out.URL)
	if res.StatusCode != http.StatusFound {
		b.t.Fatalf("authorize: %d", res.StatusCode)
	}
	return b.getURL(res.Header.Get("Location"))
}

// A signed-in user links their SSO account from settings after proving it
// is them, sees it there, and unlinks it again while they keep a password.
func TestSSOLinkFromSettings(t *testing.T) {
	s, p := ssoServer(t)
	createUser(t, s, "ann", "ann@example.com", auth.RoleUser)
	p.SetUser(oidctest.User{Subject: "42", PreferredUsername: "ann-gitea", Email: "ann@gitea.example", EmailVerified: true})
	b := newBrowser(t, s)
	b.mustLogin("ann")

	if _, body := b.get("/settings"); !strings.Contains(body, `data-sso-state="unlinked"`) || !strings.Contains(body, "data-sso-link") ||
		!strings.Contains(body, "Link your Gitea account") {
		t.Fatal("settings lacks the link button")
	}
	if st, body := b.json("POST", "/api/me/sso/link", map[string]string{}); st != http.StatusUnprocessableEntity {
		t.Errorf("link without proof: %d %s", st, body)
	}
	if st, _ := b.json("POST", "/api/me/sso/link", map[string]string{"current": "wrong password!"}); st != http.StatusUnprocessableEntity {
		t.Errorf("link with a wrong password: %d", st)
	}

	res, _ := b.linkFlow(map[string]string{"current": pw})
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/settings?sso=linked" {
		t.Fatalf("callback: %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	if b.whoami() != "ann" {
		t.Error("linking changed who is signed in")
	}
	ids := identities(t, s, "ann")
	if len(ids) != 1 || ids[0].Subject != "42" || ids[0].Provider != p.URL || ids[0].Username != "ann-gitea" {
		t.Fatalf("identities %+v", ids)
	}
	if n := countAudit(t, s, "sso.link"); n != 1 {
		t.Errorf("%d sso.link audit rows", n)
	}
	if _, body := b.get("/settings?sso=linked"); !strings.Contains(body, `data-sso-state="linked"`) || !strings.Contains(body, "data-sso-unlink") ||
		!strings.Contains(body, "ann-gitea") || !strings.Contains(body, "data-sso-linked-notice") {
		t.Error("settings does not show the linked account")
	}
	// The identity now signs ann in.
	b2 := newBrowser(t, s)
	if res, _ := b2.ssoFlow("/auth/oidc/start"); res.StatusCode != http.StatusSeeOther || b2.whoami() != "ann" {
		t.Errorf("SSO sign-in after linking: %d", res.StatusCode)
	}
	// A second link from the same provider is refused up front.
	if st, _ := b.json("POST", "/api/me/sso/link", map[string]string{"current": pw}); st != http.StatusConflict {
		t.Errorf("second link: %d", st)
	}

	if st, _ := b.json("POST", "/api/me/sso/unlink", map[string]string{}); st != http.StatusUnprocessableEntity {
		t.Errorf("unlink without proof: %d", st)
	}
	if st, body := b.json("POST", "/api/me/sso/unlink", map[string]string{"current": pw}); st != http.StatusNoContent {
		t.Fatalf("unlink: %d %s", st, body)
	}
	if ids := identities(t, s, "ann"); len(ids) != 0 {
		t.Errorf("still linked: %+v", ids)
	}
	if n := countAudit(t, s, "sso.unlink"); n != 1 {
		t.Errorf("%d sso.unlink audit rows", n)
	}
	if st, _ := b.json("POST", "/api/me/sso/unlink", map[string]string{"current": pw}); st != http.StatusNotFound {
		t.Errorf("unlink with nothing linked: %d", st)
	}
}

// An SSO account that belongs to someone else is never moved, and a link
// only completes on the session that started it.
func TestSSOLinkRefusals(t *testing.T) {
	s, p := ssoServer(t)
	createUser(t, s, "ann", "ann@example.com", auth.RoleUser)
	createUser(t, s, "bob", "bob@example.com", auth.RoleUser)
	p.SetUser(oidctest.User{Subject: "7", PreferredUsername: "gitea7"})

	// gitea7 signs in first and gets its own account.
	g := newBrowser(t, s)
	if res, _ := g.ssoFlow("/auth/oidc/start"); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("provision: %d", res.StatusCode)
	}
	b := newBrowser(t, s)
	b.mustLogin("bob")
	res, body := b.linkFlow(map[string]string{"current": pw})
	if res.StatusCode != http.StatusConflict || !strings.Contains(body, "already linked to another account") {
		t.Errorf("taking someone else's identity: %d %s", res.StatusCode, body)
	}
	if ids := identities(t, s, "gitea7"); len(ids) != 1 {
		t.Errorf("the owner lost the identity: %+v", ids)
	}
	if ids := identities(t, s, "bob"); len(ids) != 0 {
		t.Errorf("bob got it: %+v", ids)
	}

	// ann starts a link, then signs in again in the same browser (a new
	// session) before the provider answers: the link is refused.
	p.SetUser(oidctest.User{Subject: "8", PreferredUsername: "gitea8"})
	a := newBrowser(t, s)
	a.mustLogin("ann")
	st, out := a.json("POST", "/api/me/sso/link", map[string]string{"current": pw})
	if st != http.StatusOK {
		t.Fatalf("link start: %d %s", st, out)
	}
	var start struct{ URL string }
	_ = json.Unmarshal([]byte(out), &start)
	a.mustLogin("ann")
	res, _ = a.getURL(start.URL)
	res, body = a.getURL(res.Header.Get("Location"))
	if res.StatusCode != http.StatusForbidden || !strings.Contains(body, "another sign-in") {
		t.Errorf("link finished on another session: %d %s", res.StatusCode, body)
	}
	if ids := identities(t, s, "ann"); len(ids) != 0 {
		t.Errorf("linked anyway: %+v", ids)
	}
}

// Unlinking the only way an account signs in is refused; an SSO-only
// account proves itself with a recent sign-in instead of a password.
func TestSSOUnlinkLastSignIn(t *testing.T) {
	s, p := ssoServer(t)
	setupDone(t, s)
	p.SetUser(oidctest.User{Subject: "9", PreferredUsername: "gina"})
	b := newBrowser(t, s)
	if res, _ := b.ssoFlow("/auth/oidc/start"); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("sign-in: %d", res.StatusCode)
	}
	if _, body := b.get("/settings"); !strings.Contains(body, `data-sso-state="linked"`) || strings.Contains(body, "data-sso-unlink") {
		t.Error("an SSO-only account is offered unlink")
	}
	if st, body := b.json("POST", "/api/me/sso/unlink", map[string]string{}); st != http.StatusConflict || !strings.Contains(body, "only way") {
		t.Errorf("unlink the last way in: %d %s", st, body)
	}
	if ids := identities(t, s, "gina"); len(ids) != 1 {
		t.Errorf("identity gone: %+v", ids)
	}
}

// Without OIDC there is nothing to link, and settings says how to set it up.
func TestSSOLinkWithoutOIDC(t *testing.T) {
	s := testutil.NewServer(t)
	createUser(t, s, "ann", "ann@example.com", auth.RoleUser)
	createUser(t, s, "root", "root@example.com", auth.RoleAdmin)
	b := newBrowser(t, s)
	b.mustLogin("ann")
	if st, _ := b.json("POST", "/api/me/sso/link", map[string]string{"current": pw}); st != http.StatusNotFound {
		t.Errorf("link without OIDC: %d", st)
	}
	_, body := b.get("/settings")
	if !strings.Contains(body, `data-sso-state="off"`) || !strings.Contains(body, "LOOM_OIDC_") || strings.Contains(body, "data-sso-link") {
		t.Error("settings lacks the not-configured note")
	}
	if strings.Contains(body, `href="/admin/sso"`) {
		t.Error("a non-admin is sent to the admin SSO page")
	}
	r := newBrowser(t, s)
	r.mustLogin("root")
	if _, body := r.get("/settings"); !strings.Contains(body, `href="/admin/sso"`) {
		t.Error("an admin's settings lack the link to /admin/sso")
	}
}
