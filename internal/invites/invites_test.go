package invites_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/auth/oidctest"
	"github.com/Battleroid/loom/internal/mail"
	"github.com/Battleroid/loom/internal/testutil"
)

type env struct {
	t     *testing.T
	s     *testutil.Server
	admin *http.Client
}

func newEnv(t *testing.T, opts ...testutil.Option) *env {
	t.Helper()
	s := testutil.NewServer(t, append([]testutil.Option{testutil.Env("SYNC_INTERNAL_URL", "http://127.0.0.1:1")}, opts...)...)
	root := s.CreateUser(t, "root", auth.RoleAdmin)
	return &env{t: t, s: s, admin: s.SignIn(t, root.ID)}
}

func (e *env) api(c *http.Client, method, path string, body, out any) int {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = strings.NewReader(string(b))
	}
	req := e.s.Request(e.t, method, path, rd)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, text := testutil.Do(e.t, c, req)
	if out != nil && text != "" {
		if err := json.Unmarshal([]byte(text), out); err != nil {
			e.t.Fatalf("%s %s: %d %q", method, path, res.StatusCode, text)
		}
	}
	return res.StatusCode
}

type created struct {
	Invite struct {
		ID, Kind, Email, Role, State string
		SentAt                       *string
	}
	URL string
}

func (e *env) invite(body map[string]any) created {
	e.t.Helper()
	var c created
	if st := e.api(e.admin, "POST", "/api/admin/invites", body, &c); st != http.StatusCreated {
		e.t.Fatalf("create invite %v: %d", body, st)
	}
	return c
}

func path(t *testing.T, raw string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u.Path
}

func (e *env) get(c *http.Client, p string) (*http.Response, string) {
	e.t.Helper()
	return testutil.Do(e.t, c, e.s.Request(e.t, "GET", p, nil))
}

func (e *env) post(c *http.Client, p string, form url.Values) (*http.Response, string) {
	e.t.Helper()
	req := e.s.Request(e.t, "POST", p, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return testutil.Do(e.t, c, req)
}

func (e *env) count(q string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.s.App.DB.R.QueryRow(q, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func form(username, password string) url.Values {
	return url.Values{"username": {username}, "displayName": {"  Dana   Q  "}, "password": {password}}
}

func TestLinkInviteLifecycle(t *testing.T) {
	e := newEnv(t)
	c := e.invite(map[string]any{"kind": "link", "email": "Dana@Example.com", "role": "admin", "expiresIn": 3600, "next": "/b/abc?x=1"})
	if c.URL == "" || !strings.HasPrefix(c.URL, e.s.URL+"/invite/") || c.Invite.State != "pending" || c.Invite.Role != "admin" {
		t.Fatalf("created %+v", c)
	}
	p := path(t, c.URL)
	token := strings.TrimPrefix(p, "/invite/")
	// Only the hash is stored.
	if e.count(`SELECT count(*) FROM invites WHERE instr(token_hash, ?) > 0 OR id = ?`, token, token) != 0 {
		t.Fatal("token stored in the clear")
	}

	guest := e.s.Client()
	res, body := e.get(guest, p)
	if res.StatusCode != 200 || !strings.Contains(body, `value="Dana@Example.com"`) || !strings.Contains(body, `data-form="invite"`) || res.Header.Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("invite page %d", res.StatusCode)
	}
	if strings.Contains(body, "data-invite-sso") {
		t.Error("SSO button without SSO")
	}

	// A refused form leaves the invite unused.
	if res, _ := e.post(guest, p, form("dana", "short")); res.StatusCode != http.StatusUnprocessableEntity {
		t.Errorf("short password: %d", res.StatusCode)
	}
	if res, _ := e.post(guest, p, form("root", "a long enough password")); res.StatusCode != http.StatusConflict {
		t.Errorf("taken username: %d", res.StatusCode)
	}
	if e.count(`SELECT count(*) FROM invites WHERE used_at IS NULL`) != 1 {
		t.Fatal("a refused form used the invite")
	}

	f := form("dana", "a long enough password")
	f.Set("email", "Dana@Example.com") // the pre-fill, as the browser sends it
	res, _ = e.post(guest, p, f)
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/b/abc?x=1" {
		t.Fatalf("redeem: %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	if who := e.whoami(guest); who != "dana" {
		t.Fatalf("signed in as %q", who)
	}
	u, err := e.s.App.Accounts.Store().UserByUsername(context.Background(), "dana")
	if err != nil {
		t.Fatal(err)
	}
	if u.Role != auth.RoleAdmin || u.Email != "Dana@Example.com" || u.EmailVerifiedAt != nil || !u.HasPassword() {
		t.Errorf("account %+v", u)
	}
	if e.count(`SELECT count(*) FROM users WHERE id = ? AND display_name = 'Dana Q' AND must_change_password = 0`, u.ID) != 1 {
		t.Error("display name or password flag")
	}
	if e.count(`SELECT count(*) FROM invites WHERE id = ? AND used_by = ? AND used_at IS NOT NULL`, c.Invite.ID, u.ID) != 1 {
		t.Error("invite not marked used")
	}

	// Reuse is refused, the page and the form alike, with one answer.
	fresh := e.s.Client()
	if res, _ := e.get(fresh, p); res.StatusCode != http.StatusGone {
		t.Errorf("used invite page: %d", res.StatusCode)
	}
	if res, _ := e.post(fresh, p, form("eve", "a long enough password")); res.StatusCode != http.StatusGone {
		t.Errorf("used invite redeem: %d", res.StatusCode)
	}
	if res, _ := e.get(fresh, "/invite/"+strings.Repeat("A", 43)); res.StatusCode != http.StatusGone {
		t.Errorf("unknown token: %d", res.StatusCode)
	}
	if res, _ := e.get(fresh, "/invite/short"); res.StatusCode != http.StatusGone {
		t.Errorf("malformed token: %d", res.StatusCode)
	}

	var list struct {
		Invites []struct{ ID, State, UsedByName string }
	}
	if st := e.api(e.admin, "GET", "/api/admin/invites", nil, &list); st != 200 || len(list.Invites) != 1 || list.Invites[0].State != "used" || list.Invites[0].UsedByName != "Dana Q" {
		t.Errorf("list: %d %+v", st, list)
	}
	for _, a := range []string{"invite.create", "invite.redeem", "user.register"} {
		if e.count(`SELECT count(*) FROM audit_log WHERE action = ?`, a) != 1 {
			t.Errorf("audit %s missing", a)
		}
	}
	if e.count(`SELECT count(*) FROM audit_log WHERE action = 'auth.login' AND json_extract(details, '$.method') = 'invite'`) != 1 {
		t.Error("sign-in not audited")
	}
}

func TestInviteAdminOnlyAndValidation(t *testing.T) {
	e := newEnv(t)
	ann := e.s.CreateUser(t, "ann", auth.RoleUser)
	ac := e.s.SignIn(t, ann.ID)
	if st := e.api(ac, "POST", "/api/admin/invites", map[string]any{"kind": "link"}, nil); st != http.StatusForbidden {
		t.Errorf("non-admin create: %d", st)
	}
	if st := e.api(ac, "GET", "/api/admin/invites", nil, nil); st != http.StatusForbidden {
		t.Errorf("non-admin list: %d", st)
	}
	for _, b := range []map[string]any{
		{"kind": "carrier-pigeon"},
		{"kind": "link", "role": "owner"},
		{"kind": "link", "expiresIn": 365 * 86400},
		{"kind": "link", "email": "not an address"},
	} {
		if st := e.api(e.admin, "POST", "/api/admin/invites", b, nil); st != http.StatusUnprocessableEntity {
			t.Errorf("%v: %d", b, st)
		}
	}
	// Email is hidden and refused while no sender is configured.
	if st := e.api(e.admin, "POST", "/api/admin/invites", map[string]any{"kind": "email", "email": "x@example.com"}, nil); st != http.StatusConflict {
		t.Errorf("email without SMTP: %d", st)
	}
	if _, body := e.get(e.admin, "/admin/invites"); strings.Contains(body, `value="email"`) {
		t.Error("email option shown without SMTP")
	}
	// An address that already has an account gets no invite.
	if st := e.api(e.admin, "POST", "/api/admin/invites", map[string]any{"kind": "link", "email": "root2@example.com"}, nil); st != http.StatusCreated {
		t.Errorf("free address: %d", st)
	}
}

func TestEmailInvite(t *testing.T) {
	fm := &mail.Fake{}
	e := newEnv(t, testutil.Mail(fm))
	if _, body := e.get(e.admin, "/admin/invites"); !strings.Contains(body, `value="email"`) {
		t.Error("email option hidden with a sender")
	}
	if st := e.api(e.admin, "POST", "/api/admin/invites", map[string]any{"kind": "email"}, nil); st != http.StatusUnprocessableEntity {
		t.Errorf("email invite without an address: %d", st)
	}
	c := e.invite(map[string]any{"kind": "email", "email": "fern@example.com"})
	if c.URL != "" || c.Invite.SentAt == nil {
		t.Errorf("email invite answer %+v", c)
	}
	m := lastMail(t, fm)
	if len(m.To) != 1 || m.To[0] != "fern@example.com" || !strings.Contains(m.Subject, "invited") {
		t.Fatalf("message %+v", m)
	}
	link := regexp.MustCompile(`https://\S+/invite/[A-Za-z0-9_-]{43}`).FindString(m.Text)
	if link == "" {
		t.Fatalf("no link in %q", m.Text)
	}
	// Email invites expire in 7 days unless told otherwise.
	if e.count(`SELECT count(*) FROM invites WHERE id = ? AND expires_at - created_at = ?`, c.Invite.ID, int64(7*24*3600*1000)) != 1 {
		t.Error("default expiry")
	}

	guest := e.s.Client()
	p := path(t, link)
	_, body := e.get(guest, p)
	if !strings.Contains(body, `value="fern@example.com" readonly`) {
		t.Error("the address is not fixed on the page")
	}
	// The address is the invite's, whatever the form says, and counts as verified.
	f := form("fern", "a long enough password")
	f.Set("email", "someone-else@example.com")
	if res, _ := e.post(guest, p, f); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("redeem: %d", res.StatusCode)
	}
	u, err := e.s.App.Accounts.Store().UserByUsername(context.Background(), "fern")
	if err != nil {
		t.Fatal(err)
	}
	if u.Email != "fern@example.com" || u.EmailVerifiedAt == nil {
		t.Errorf("email %q verified %v", u.Email, u.EmailVerifiedAt)
	}
	if e.count(`SELECT count(*) FROM audit_log WHERE action = 'invite.send'`) != 1 {
		t.Error("send not audited")
	}

	// A sender that refuses leaves no invite behind.
	fm.FailWith(errors.New("smtp: 554 no"))
	before := e.count(`SELECT count(*) FROM invites`)
	if st := e.api(e.admin, "POST", "/api/admin/invites", map[string]any{"kind": "email", "email": "gail@example.com"}, nil); st != http.StatusBadGateway {
		t.Errorf("refused send: %d", st)
	}
	if e.count(`SELECT count(*) FROM invites`) != before {
		t.Error("an unsent invite was kept")
	}
	// The address of an existing account is refused.
	fm.FailWith(nil)
	if st := e.api(e.admin, "POST", "/api/admin/invites", map[string]any{"kind": "email", "email": "FERN@example.com"}, nil); st != http.StatusConflict {
		t.Errorf("existing address: %d", st)
	}
}

func TestInviteExpiryAndRevoke(t *testing.T) {
	e := newEnv(t)
	exp := e.invite(map[string]any{"kind": "link", "expiresIn": 60})
	if _, err := e.s.App.DB.W.Exec(`UPDATE invites SET expires_at = created_at - 1 WHERE id = ?`, exp.Invite.ID); err != nil {
		t.Fatal(err)
	}
	guest := e.s.Client()
	if res, _ := e.get(guest, path(t, exp.URL)); res.StatusCode != http.StatusGone {
		t.Errorf("expired page: %d", res.StatusCode)
	}
	if res, _ := e.post(guest, path(t, exp.URL), form("hal", "a long enough password")); res.StatusCode != http.StatusGone {
		t.Errorf("expired redeem: %d", res.StatusCode)
	}
	var list struct{ Invites []struct{ ID, State string } }
	e.api(e.admin, "GET", "/api/admin/invites", nil, &list)
	if len(list.Invites) != 1 || list.Invites[0].State != "expired" {
		t.Errorf("list %+v", list)
	}

	rev := e.invite(map[string]any{"kind": "link"})
	if st := e.api(e.admin, "DELETE", "/api/admin/invites/"+rev.Invite.ID, nil, nil); st != http.StatusNoContent {
		t.Fatalf("revoke: %d", st)
	}
	if st := e.api(e.admin, "DELETE", "/api/admin/invites/"+rev.Invite.ID, nil, nil); st != http.StatusConflict {
		t.Errorf("revoke twice: %d", st)
	}
	if st := e.api(e.admin, "DELETE", "/api/admin/invites/aaaaaaaaaaaaaaaa", nil, nil); st != http.StatusNotFound {
		t.Errorf("revoke unknown: %d", st)
	}
	if res, _ := e.post(guest, path(t, rev.URL), form("ivy", "a long enough password")); res.StatusCode != http.StatusGone {
		t.Errorf("revoked redeem: %d", res.StatusCode)
	}
	if e.count(`SELECT count(*) FROM users WHERE username IN ('hal', 'ivy')`) != 0 {
		t.Error("an account was made")
	}
	if e.count(`SELECT count(*) FROM audit_log WHERE action = 'invite.revoke' AND target = ?`, "invite:"+rev.Invite.ID) != 1 {
		t.Error("revoke not audited")
	}
}

func TestInviteRedeemRateLimit(t *testing.T) {
	e := newEnv(t)
	guest := e.s.Client()
	limited := false
	for i := 0; i < 30 && !limited; i++ {
		res, _ := e.get(guest, "/invite/"+strings.Repeat("B", 43))
		switch res.StatusCode {
		case http.StatusGone:
		case http.StatusTooManyRequests:
			limited = i >= 20 && res.Header.Get("Retry-After") != ""
			if !limited {
				t.Fatalf("limited after %d", i)
			}
		default:
			t.Fatalf("status %d", res.StatusCode)
		}
	}
	if !limited {
		t.Fatal("never rate limited")
	}
	// The budget is per address: a good token is refused too while it lasts.
	c := e.invite(map[string]any{"kind": "link"})
	if res, _ := e.get(guest, path(t, c.URL)); res.StatusCode != http.StatusTooManyRequests {
		t.Errorf("good token while limited: %d", res.StatusCode)
	}
}

func TestInvitePasswordLoginOff(t *testing.T) {
	e, _ := ssoEnv(t, testutil.Env("PASSWORD_LOGIN", "false"))
	c := e.invite(map[string]any{"kind": "link"})
	guest := e.s.Client()
	_, body := e.get(guest, path(t, c.URL))
	if strings.Contains(body, `data-form="invite"`) {
		t.Error("password form shown with password sign-in off")
	}
	if !strings.Contains(body, "Continue with Gitea") {
		t.Error("no SSO button")
	}
	if res, _ := e.post(guest, path(t, c.URL), form("jo", "a long enough password")); res.StatusCode != http.StatusForbidden {
		t.Errorf("password redeem: %d", res.StatusCode)
	}
}

func ssoEnv(t *testing.T, opts ...testutil.Option) (*env, *oidctest.Provider) {
	t.Helper()
	p := oidctest.New(t)
	base := []testutil.Option{
		testutil.OIDCClient(p.Client()),
		testutil.Env("OIDC_ISSUER", p.URL),
		testutil.Env("OIDC_CLIENT_ID", p.ClientID),
		testutil.Env("OIDC_CLIENT_SECRET", p.ClientSecret),
		testutil.Env("OIDC_NAME", "Gitea"),
	}
	return newEnv(t, append(base, opts...)...), p
}

// sso runs "Continue with Gitea" from the invite page through the stub
// provider and returns the callback's answer.
func (e *env) sso(c *http.Client, invitePath string) *http.Response {
	e.t.Helper()
	res, _ := e.get(c, invitePath+"/sso")
	if res.StatusCode != http.StatusFound {
		e.t.Fatalf("sso start: %d", res.StatusCode)
	}
	at := func(u string) *http.Response {
		req, err := http.NewRequestWithContext(context.Background(), "GET", u, nil)
		if err != nil {
			e.t.Fatal(err)
		}
		r, _ := testutil.Do(e.t, c, req)
		return r
	}
	res = at(res.Header.Get("Location"))
	if res.StatusCode != http.StatusFound {
		e.t.Fatalf("authorize: %d", res.StatusCode)
	}
	return at(res.Header.Get("Location"))
}

func TestInviteSSO(t *testing.T) {
	// No auto-provision: without the invite, this identity gets no account.
	e, p := ssoEnv(t)
	c := e.invite(map[string]any{"kind": "link", "role": "admin", "next": "/b/xyz"})
	ip := path(t, c.URL)
	guest := e.s.Client()
	_, body := e.get(guest, ip)
	// A plain link (GET): a form POST redirected to the provider would hit
	// the CSP's form-action 'self' in Chromium.
	if !strings.Contains(body, "Continue with Gitea") || !strings.Contains(body, `data-form="invite"`) || !strings.Contains(body, `href="`+ip+`/sso"`) {
		t.Fatal("invite page lacks the SSO button or the form")
	}

	p.SetUser(oidctest.User{Subject: "77", PreferredUsername: "kim", Email: "kim@example.com", EmailVerified: true})
	res := e.sso(guest, ip)
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/b/xyz" {
		t.Fatalf("callback: %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	if who := e.whoami(guest); who != "kim" {
		t.Fatalf("signed in as %q", who)
	}
	u, err := e.s.App.Accounts.Store().UserByUsername(context.Background(), "kim")
	if err != nil {
		t.Fatal(err)
	}
	ids, err := e.s.App.Accounts.Store().Identities(context.Background(), u.ID)
	if err != nil || len(ids) != 1 || ids[0].Subject != "77" {
		t.Fatalf("identities %+v %v", ids, err)
	}
	if u.Role != auth.RoleAdmin || u.HasPassword() || u.Email != "kim@example.com" || u.EmailVerifiedAt == nil {
		t.Errorf("account %+v", u)
	}
	if e.count(`SELECT count(*) FROM invites WHERE used_by = ?`, u.ID) != 1 ||
		e.count(`SELECT count(*) FROM audit_log WHERE action = 'invite.redeem' AND json_extract(details, '$.method') = 'sso'`) != 1 {
		t.Error("invite not used or not audited")
	}

	// The same invite again, by someone else: refused, and nobody is made.
	other := e.s.Client()
	if res, _ := e.get(other, ip+"/sso"); res.StatusCode != http.StatusGone {
		t.Errorf("used invite sso start: %d", res.StatusCode)
	}

	// An identity that already has an account just signs in; its invite stays unused.
	c2 := e.invite(map[string]any{"kind": "link"})
	res = e.sso(e.s.Client(), path(t, c2.URL))
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("known identity: %d", res.StatusCode)
	}
	if e.count(`SELECT count(*) FROM invites WHERE id = ? AND used_at IS NULL`, c2.Invite.ID) != 1 {
		t.Error("a known identity used an invite")
	}

	// Revoked between the start and the callback: refused at the callback.
	c3 := e.invite(map[string]any{"kind": "link"})
	late := e.s.Client()
	res, _ = e.get(late, path(t, c3.URL)+"/sso")
	if st := e.api(e.admin, "DELETE", "/api/admin/invites/"+c3.Invite.ID, nil, nil); st != http.StatusNoContent {
		t.Fatal(st)
	}
	req, _ := http.NewRequestWithContext(context.Background(), "GET", res.Header.Get("Location"), nil)
	p.SetUser(oidctest.User{Subject: "88", PreferredUsername: "lou"})
	res, _ = testutil.Do(t, late, req)
	req, _ = http.NewRequestWithContext(context.Background(), "GET", res.Header.Get("Location"), nil)
	if res, _ = testutil.Do(t, late, req); res.StatusCode != http.StatusGone {
		t.Errorf("revoked mid-flow: %d", res.StatusCode)
	}
	if e.count(`SELECT count(*) FROM users WHERE username = 'lou'`) != 0 {
		t.Error("revoked invite made an account")
	}
}

func TestInviteSSOAllowedGroups(t *testing.T) {
	// The group gate still holds for invited people.
	e, p := ssoEnv(t, testutil.Env("OIDC_ALLOWED_GROUPS", "staff"))
	c := e.invite(map[string]any{"kind": "link"})
	p.SetUser(oidctest.User{Subject: "99", PreferredUsername: "max", Groups: []string{"guests"}})
	if res := e.sso(e.s.Client(), path(t, c.URL)); res.StatusCode != http.StatusForbidden {
		t.Errorf("outside the groups: %d", res.StatusCode)
	}
	if e.count(`SELECT count(*) FROM invites WHERE used_at IS NULL`) != 1 {
		t.Error("the refused sign-in used the invite")
	}
}

// whoami is the username whose session the client's cookie holds (read from
// the sessions table: only the cookie's SHA-256 is stored), or "".
func (e *env) whoami(c *http.Client) string {
	e.t.Helper()
	if res, _ := e.get(c, "/"); res.StatusCode != http.StatusOK {
		return "" // not signed in, or not let in
	}
	u, _ := url.Parse(e.s.URL)
	for _, ck := range c.Jar.Cookies(u) {
		if ck.Name != e.s.App.Accounts.SessionCookie() {
			continue
		}
		h := sha256.Sum256([]byte(ck.Value))
		var name string
		if err := e.s.App.DB.R.QueryRow(`SELECT u.username FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.id = ?`, h[:]).Scan(&name); err == nil {
			return name
		}
	}
	return ""
}

// lastMail is the last message the fake sender recorded.
func lastMail(t *testing.T, f *mail.Fake) mail.Message {
	t.Helper()
	sent := f.Sent()
	if len(sent) == 0 {
		t.Fatal("no email sent")
	}
	return sent[len(sent)-1]
}

// Invites send through App.Mail: the sender the app was given (here the
// fake), built from the same mail.InviteEmail template the SMTP path uses.
// With LOOM_SMTP_HOST set and no override, App.Mail is the real SMTP queue
// and the invite page offers email. Nothing is sent in that half.
func TestInviteMailIsAppMail(t *testing.T) {
	fm := &mail.Fake{}
	e := newEnv(t, testutil.Mail(fm))
	if e.s.App.Mail != mail.Sender(fm) {
		t.Fatalf("App.Mail is %T, not the sender the app was given", e.s.App.Mail)
	}
	c := e.invite(map[string]any{"kind": "email", "email": "lee@example.com", "expiresIn": 3 * 86400})
	m := lastMail(t, fm)
	if !strings.Contains(m.Subject, "invited you to loom") || !strings.Contains(m.Text, "works for 3 days") || !strings.Contains(m.Text, "/invite/") || m.HTML == "" {
		t.Errorf("not the InviteEmail template: %q / %q (html %d bytes)", m.Subject, m.Text, len(m.HTML))
	}
	if c.Invite.SentAt == nil {
		t.Error("not marked sent")
	}

	smtp := newEnv(t, testutil.Env("SMTP_HOST", "127.0.0.1"), testutil.Env("SMTP_PORT", "1"), testutil.Env("SMTP_TLS", "none"),
		testutil.Env("SMTP_FROM", "loom@example.com"))
	if _, ok := smtp.s.App.Mail.(*mail.Queue); !ok {
		t.Fatalf("with SMTP configured, App.Mail is %T", smtp.s.App.Mail)
	}
	if _, body := smtp.get(smtp.admin, "/admin/invites"); !strings.Contains(body, `value="email"`) {
		t.Error("email option hidden with SMTP configured")
	}
}
