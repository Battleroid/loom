package accounts_test

// Passkeys (ported from snap-share's passkey_test.go): registration from
// settings, sign-in without a password, the second step, proofs, and the
// checks the relying party owns (origin, RP ID, user verification,
// counters, single-use challenges).

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Battleroid/loom/internal/accounts/webauthntest"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/testutil"
)

func newAuthenticator(e *mfaEnv) *webauthntest.Authenticator {
	return webauthntest.New(e.s.URL)
}

// ceremony posts a form the way webauthn.js does and returns the raw JSON.
func (b *browser) ceremony(path string, form url.Values) (int, []byte) {
	b.t.Helper()
	res, body := b.post(path, form, func(r *http.Request) { r.Header.Set("Accept", "application/json") })
	return res.StatusCode, []byte(body)
}

// finish posts a credential as JSON (sign-in and second step) and decodes the answer.
func (b *browser) finish(path string, cred []byte) (int, map[string]string) {
	b.t.Helper()
	req := b.s.Request(b.t, "POST", path, bytes.NewReader(cred))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	res, body := b.do(req)
	var out map[string]string
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		b.t.Fatalf("%s: not JSON (%d): %s", path, res.StatusCode, body)
	}
	return res.StatusCode, out
}

// addPasskey registers a passkey from a through the settings API, with the
// proof in proof, and returns the finish status and answer.
func (b *browser) addPasskey(a *webauthntest.Authenticator, proof map[string]string) (int, string) {
	b.t.Helper()
	st, opts := b.json("POST", "/api/me/mfa/passkeys/begin", proof)
	if st != http.StatusOK {
		b.t.Fatalf("passkeys/begin: %d %s", st, opts)
	}
	cred, _, err := a.Create([]byte(opts))
	if err != nil {
		b.t.Fatalf("create: %v", err)
	}
	return b.json("POST", "/api/me/mfa/passkeys/finish", `{"credential":`+string(cred)+`}`)
}

func (b *browser) mustAddPasskey(a *webauthntest.Authenticator, proof map[string]string) []string {
	b.t.Helper()
	st, body := b.addPasskey(a, proof)
	if st != http.StatusOK {
		b.t.Fatalf("passkeys/finish: %d %s", st, body)
	}
	var out struct {
		RecoveryCodes []string `json:"recoveryCodes"`
	}
	_ = json.Unmarshal([]byte(body), &out)
	return out.RecoveryCodes
}

// passkeyLogin signs in with a passkey from a, as the sign-in button does.
func (b *browser) passkeyLogin(a *webauthntest.Authenticator, next string) (int, map[string]string) {
	b.t.Helper()
	status, opts := b.ceremony("/login/passkey/begin", url.Values{"next": {next}})
	if status != http.StatusOK {
		var out map[string]string
		_ = json.Unmarshal(opts, &out)
		return status, out
	}
	cred, err := a.Get(opts)
	if err != nil {
		b.t.Fatalf("get: %v", err)
	}
	return b.finish("/login/passkey/finish", cred)
}

// mfaPasskey runs the passkey second step for this browser's mfa_login.
func (b *browser) mfaPasskey(a *webauthntest.Authenticator) (int, map[string]string) {
	b.t.Helper()
	status, opts := b.ceremony("/login/2fa/passkey/begin", nil)
	if status != http.StatusOK {
		b.t.Fatalf("2fa/passkey/begin: %d %s", status, opts)
	}
	cred, err := a.Get(opts)
	if err != nil {
		b.t.Fatalf("get: %v", err)
	}
	return b.finish("/login/2fa/passkey/finish", cred)
}

// proof makes a passkey assertion for confirmOwner, as the proof button does.
func (b *browser) proof(a *webauthntest.Authenticator) string {
	b.t.Helper()
	st, opts := b.json("POST", "/api/me/mfa/reauth/passkey", nil)
	if st != http.StatusOK {
		b.t.Fatalf("reauth/passkey: %d %s", st, opts)
	}
	cred, err := a.Get([]byte(opts))
	if err != nil {
		b.t.Fatalf("get: %v", err)
	}
	return string(cred)
}

func passkeyIDs(t *testing.T, s *testutil.Server, uid string) []int64 {
	t.Helper()
	rows, err := s.App.DB.R.Query(`SELECT id FROM webauthn_credentials WHERE user_id = ? ORDER BY id`, uid)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	return ids
}

func passkeyNames(t *testing.T, s *testutil.Server) string {
	t.Helper()
	rows, err := s.App.DB.R.Query(`SELECT name FROM webauthn_credentials ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		names = append(names, n)
	}
	return strings.Join(names, ",")
}

func TestPasskeyRegisterAndSignIn(t *testing.T) {
	e := newMFAEnv(t)
	ann := e.user("ann", auth.RoleUser)
	b := newBrowser(t, e.s)
	b.mustLogin("ann")
	a := newAuthenticator(e)

	// Adding needs the password.
	if st, body := b.json("POST", "/api/me/mfa/passkeys/begin", map[string]string{"current": "wrong password!"}); st != http.StatusUnprocessableEntity {
		t.Fatalf("begin with a wrong password: %d %s", st, body)
	}
	if codes := b.mustAddPasskey(a, map[string]string{"current": pw}); len(codes) != 10 {
		t.Fatalf("first passkey: %d recovery codes, want 10", len(codes))
	}
	if n := countAudit(t, e.s, "mfa.passkey_added"); n != 1 {
		t.Fatalf("mfa.passkey_added audited %d times", n)
	}
	var handle []byte
	_ = e.s.App.DB.R.QueryRow(`SELECT webauthn_id FROM users WHERE id = ?`, ann.ID).Scan(&handle)
	if len(handle) != 32 {
		t.Fatalf("user handle is %d bytes", len(handle))
	}
	if _, body := b.get("/settings"); !strings.Contains(body, `data-passkey-name="Passkey"`) {
		t.Fatal("settings don't list the passkey")
	}

	// A second registration excludes the first credential, so the same
	// authenticator refuses (a browser's InvalidStateError).
	st, opts := b.json("POST", "/api/me/mfa/passkeys/begin", map[string]string{"current": pw, "passkey": b.proof(a)})
	if st != http.StatusOK {
		t.Fatalf("second begin: %d %s", st, opts)
	}
	if !strings.Contains(opts, `"excludeCredentials":[{"type":"public-key","id":"`+base64.RawURLEncoding.EncodeToString(a.Credentials[0].ID)) {
		t.Fatalf("excludeCredentials doesn't list the passkey: %s", opts)
	}
	if _, _, err := a.Create([]byte(opts)); !errors.Is(err, webauthntest.ErrExcluded) {
		t.Fatalf("create with the same authenticator: %v", err)
	}

	// Signed out, the passkey alone signs in (it verified the user). Only a
	// local next is followed.
	other := newBrowser(t, e.s)
	st2, out := other.passkeyLogin(a, "/settings")
	if st2 != http.StatusOK || out["redirect"] != "/settings" {
		t.Fatalf("passkey sign-in: %d %v", st2, out)
	}
	if other.whoami() != "ann" || lastLoginMethod(t, e.s) != "passkey" {
		t.Fatalf("after a passkey sign-in: %q %q", other.whoami(), lastLoginMethod(t, e.s))
	}
	if _, out := newBrowser(t, e.s).passkeyLogin(a, "//evil.example/x"); out["redirect"] != "/" {
		t.Fatalf("next //evil.example: redirect %q", out["redirect"])
	}
}

func TestPasskeyUserVerification(t *testing.T) {
	e := newMFAEnv(t)
	e.user("ann", auth.RoleUser)
	b := newBrowser(t, e.s)
	b.mustLogin("ann")
	a := newAuthenticator(e)
	b.mustAddPasskey(a, map[string]string{"current": pw})

	if _, opts := newBrowser(t, e.s).ceremony("/login/passkey/begin", nil); !strings.Contains(string(opts), `"userVerification":"required"`) {
		t.Fatalf("passkey sign-in options: %s", opts)
	}
	// An assertion without it is refused: alone, a passkey has to be two factors.
	a.UserVerified = false
	c := newBrowser(t, e.s)
	if status, out := c.passkeyLogin(a, "/"); status != http.StatusUnauthorized {
		t.Fatalf("sign-in without user verification: %d %v", status, out)
	}
	if c.whoami() != "" || countAudit(t, e.s, "auth.login_failed") != 1 {
		t.Fatal("signed in without user verification, or not audited")
	}
	// After the password, presence is enough (PIN-less security keys).
	c.passwordStep("ann")
	if c.whoami() != "" {
		t.Fatal("the password alone signed in")
	}
	_, opts := c.ceremony("/login/2fa/passkey/begin", nil)
	if !strings.Contains(string(opts), `"userVerification":"preferred"`) || !strings.Contains(string(opts), `"allowCredentials"`) {
		t.Fatalf("second-step options: %s", opts)
	}
	if status, out := c.mfaPasskey(a); status != http.StatusOK || out["redirect"] != "/" {
		t.Fatalf("second step: %d %v", status, out)
	}
	if c.whoami() != "ann" || lastLoginMethod(t, e.s) != "password+passkey" {
		t.Fatalf("after the second step: %q %q", c.whoami(), lastLoginMethod(t, e.s))
	}
}

func TestPasskeyOriginsAndRPID(t *testing.T) {
	e := newMFAEnv(t)
	ann := e.user("ann", auth.RoleUser)
	b := newBrowser(t, e.s)
	b.mustLogin("ann")
	good := newAuthenticator(e)
	b.mustAddPasskey(good, map[string]string{"current": pw})
	host := strings.TrimPrefix(e.s.URL, "https://")
	for _, tc := range []struct {
		name string
		mut  func(a *webauthntest.Authenticator)
	}{
		{"another origin", func(a *webauthntest.Authenticator) { a.Origin = "https://" + host + ".evil.example" }},
		{"http", func(a *webauthntest.Authenticator) { a.Origin = "http://" + host }},
		{"another RP ID", func(a *webauthntest.Authenticator) { a.RPID = "evil.example" }},
		{"a cross-origin frame", func(a *webauthntest.Authenticator) { a.CrossOrigin = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newAuthenticator(e)
			a.Use = good.Credentials[0]
			tc.mut(a)
			c := newBrowser(t, e.s)
			if status, out := c.passkeyLogin(a, "/"); status != http.StatusUnauthorized {
				t.Errorf("sign-in: %d %v", status, out)
			}
			if c.whoami() != "" {
				t.Error("signed in")
			}
			fresh := newAuthenticator(e)
			tc.mut(fresh)
			if st, _ := b.addPasskey(fresh, map[string]string{"current": pw, "passkey": b.proof(good)}); st != http.StatusUnprocessableEntity {
				t.Errorf("registration: %d", st)
			}
		})
	}
	if n := len(passkeyIDs(t, e.s, ann.ID)); n != 1 {
		t.Fatalf("%d passkeys after refused registrations", n)
	}
	if status, _ := newBrowser(t, e.s).passkeyLogin(good, "/"); status != http.StatusOK {
		t.Fatalf("good sign-in: %d", status)
	}
}

func TestPasskeyCounter(t *testing.T) {
	e := newMFAEnv(t)
	e.user("ann", auth.RoleUser)
	b := newBrowser(t, e.s)
	b.mustLogin("ann")
	a := newAuthenticator(e)
	b.mustAddPasskey(a, map[string]string{"current": pw})
	cred := a.Credentials[0]
	for i := range 2 {
		if status, out := newBrowser(t, e.s).passkeyLogin(a, "/"); status != http.StatusOK {
			t.Fatalf("sign-in %d: %d %v", i, status, out)
		}
	}
	// A copy of the key whose counter is level with, then behind, the stored 2.
	for _, last := range []uint32{1, 0} {
		cred.SignCount = last // Get adds one
		c := newBrowser(t, e.s)
		status, out := c.passkeyLogin(a, "/")
		if status != http.StatusUnauthorized || !strings.Contains(out["error"], "copied") || c.whoami() != "" {
			t.Fatalf("counter %d against 2: %d %v", last+1, status, out)
		}
	}
	if n := countAudit(t, e.s, "auth.passkey_clone"); n != 2 {
		t.Fatalf("auth.passkey_clone audited %d times, want 2", n)
	}
	cred.SignCount = 5
	if status, _ := newBrowser(t, e.s).passkeyLogin(a, "/"); status != http.StatusOK {
		t.Fatalf("counter ahead: %d", status)
	}
	cred.SignCount = 1
	c := newBrowser(t, e.s)
	c.passwordStep("ann")
	if status, out := c.mfaPasskey(a); status != http.StatusUnprocessableEntity || !strings.Contains(out["error"], "copied") || c.whoami() != "" {
		t.Fatalf("second step with a cloned key: %d %v", status, out)
	}
}

func TestPasskeySecondStepOwnCredentialsOnly(t *testing.T) {
	e := newMFAEnv(t)
	ann := e.user("ann", auth.RoleUser)
	e.user("bob", auth.RoleUser)
	ba, bb := newBrowser(t, e.s), newBrowser(t, e.s)
	ba.mustLogin("ann")
	bb.mustLogin("bob")
	annKey, annKey2, bobKey := newAuthenticator(e), newAuthenticator(e), newAuthenticator(e)
	ba.mustAddPasskey(annKey, map[string]string{"current": pw})
	ba.mustAddPasskey(annKey2, map[string]string{"current": pw, "passkey": ba.proof(annKey)})
	bb.mustAddPasskey(bobKey, map[string]string{"current": pw})

	c := newBrowser(t, e.s)
	c.passwordStep("ann")
	bobKey.IgnoreLists = true
	if status, out := c.mfaPasskey(bobKey); status != http.StatusUnprocessableEntity {
		t.Fatalf("bob's passkey for ann: %d %v", status, out)
	}
	// A passkey removed after the step began.
	_, opts := c.ceremony("/login/2fa/passkey/begin", nil)
	assertion, err := annKey2.Get(opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.App.DB.W.Exec(`DELETE FROM webauthn_credentials WHERE id = ?`, passkeyIDs(t, e.s, ann.ID)[1]); err != nil {
		t.Fatal(err)
	}
	if status, out := c.finish("/login/2fa/passkey/finish", assertion); status != http.StatusUnprocessableEntity || c.whoami() != "" {
		t.Fatalf("deleted passkey: %d %v", status, out)
	}
	// Failed passkeys count as attempts on the challenge, which then ends.
	for range 3 {
		if status, _ := c.mfaPasskey(bobKey); status != http.StatusUnprocessableEntity {
			t.Fatalf("failed passkey: %d", status)
		}
	}
	if status, out := c.mfaPasskey(bobKey); status != http.StatusUnauthorized || out["redirect"] != "/login" {
		t.Fatalf("after 5 failed passkeys: %d %v", status, out)
	}
	// They spent nothing else: the password opens the step again, and Ann's
	// own passkey finishes it.
	c.passwordStep("ann")
	if status, out := c.mfaPasskey(annKey); status != http.StatusOK || c.whoami() != "ann" {
		t.Fatalf("ann's passkey: %d %v", status, out)
	}
}

func TestPasskeyChallengeSingleUseAndBound(t *testing.T) {
	e := newMFAEnv(t)
	ann := e.user("ann", auth.RoleUser)
	b := newBrowser(t, e.s)
	b.mustLogin("ann")
	a := newAuthenticator(e)
	a.Counting = false // so only the challenge can stop a replay
	b.mustAddPasskey(a, map[string]string{"current": pw})

	c := newBrowser(t, e.s)
	_, opts := c.ceremony("/login/passkey/begin", nil)
	assertion, _ := a.Get(opts)
	if status, _ := c.finish("/login/passkey/finish", assertion); status != http.StatusOK {
		t.Fatalf("first finish: %d", status)
	}
	d := newBrowser(t, e.s)
	_, _ = d.ceremony("/login/passkey/begin", nil)
	for i, x := range []*browser{c, d, newBrowser(t, e.s)} {
		if status, _ := x.finish("/login/passkey/finish", assertion); status == http.StatusOK {
			t.Fatalf("browser %d: a sign-in assertion worked twice", i)
		}
	}
	// Registration: a finish works once, and only with the browser's challenge.
	_, regOpts := b.json("POST", "/api/me/mfa/passkeys/begin", map[string]string{"current": pw, "passkey": b.proof(a)})
	cred, _, err := newAuthenticator(e).Create([]byte(regOpts))
	if err != nil {
		t.Fatal(err)
	}
	body := `{"credential":` + string(cred) + `}`
	g := newBrowser(t, e.s)
	g.passwordStep("ann")
	g.mfaPasskey(a)
	if st, _ := g.json("POST", "/api/me/mfa/passkeys/finish", body); st != http.StatusConflict {
		t.Fatalf("registration finished in another browser: %d", st)
	}
	if st, _ := b.json("POST", "/api/me/mfa/passkeys/finish", body); st != http.StatusOK {
		t.Fatalf("registration finish: %d", st)
	}
	if st, _ := b.json("POST", "/api/me/mfa/passkeys/finish", body); st != http.StatusConflict {
		t.Fatalf("registration finished twice: %d", st)
	}
	if n := len(passkeyIDs(t, e.s, ann.ID)); n != 2 {
		t.Fatalf("%d passkeys, want 2", n)
	}
}

func TestPasskeyCrossOriginRefused(t *testing.T) {
	e := newMFAEnv(t)
	ann := e.user("ann", auth.RoleUser)
	b := newBrowser(t, e.s)
	b.mustLogin("ann")
	b.mustAddPasskey(newAuthenticator(e), map[string]string{"current": pw})
	var before int
	_ = e.s.App.DB.R.QueryRow(`SELECT count(*) FROM auth_challenges`).Scan(&before)
	crossSite := func(r *http.Request) {
		r.Header.Set("Accept", "application/json")
		r.Header.Set("Sec-Fetch-Site", "cross-site")
		r.Header.Set("Origin", "https://evil.example")
	}
	id := passkeyIDs(t, e.s, ann.ID)[0]
	for _, path := range []string{
		"/login/passkey/begin", "/login/passkey/finish", "/login/2fa", "/login/2fa/passkey/begin", "/login/2fa/passkey/finish",
		"/api/me/mfa/passkeys/begin", "/api/me/mfa/passkeys/finish", "/api/me/mfa/reauth/passkey",
		"/api/me/mfa/totp", "/api/me/mfa/totp/remove", "/api/me/mfa/recovery", fmt.Sprintf("/api/me/mfa/passkeys/%d/remove", id),
	} {
		if res, _ := b.post(path, url.Values{"current": {pw}}, crossSite); res.StatusCode != http.StatusForbidden {
			t.Errorf("cross-site POST %s: %d, want 403", path, res.StatusCode)
		}
	}
	var after int
	_ = e.s.App.DB.R.QueryRow(`SELECT count(*) FROM auth_challenges`).Scan(&after)
	if after != before || passkeyNames(t, e.s) != "Passkey" {
		t.Fatalf("cross-site requests made %d challenges; passkeys %q", after-before, passkeyNames(t, e.s))
	}
}

// Proofs: an assertion with user verification against this browser's
// reauth challenge, once.
func TestPasskeyProof(t *testing.T) {
	e := newMFAEnv(t)
	e.user("ann", auth.RoleUser)
	b := newBrowser(t, e.s)
	b.mustLogin("ann")
	a := newAuthenticator(e)
	b.mustAddPasskey(a, map[string]string{"current": pw})
	proof := b.proof(a)
	if st, _ := b.json("POST", "/api/me/mfa/recovery", map[string]string{"current": pw, "passkey": proof}); st != http.StatusOK {
		t.Fatalf("with a passkey proof: %d", st)
	}
	if st, _ := b.json("POST", "/api/me/mfa/recovery", map[string]string{"current": pw, "passkey": proof}); st != http.StatusUnprocessableEntity {
		t.Fatalf("the same proof again: %d", st)
	}
	a.UserVerified = false
	if st, _ := b.json("POST", "/api/me/mfa/recovery", map[string]string{"current": pw, "passkey": b.proof(a)}); st != http.StatusUnprocessableEntity {
		t.Fatalf("a proof without user verification: %d", st)
	}
	a.UserVerified = true
	// Another browser's reauth challenge doesn't open.
	c := newBrowser(t, e.s)
	c.passwordStep("ann")
	c.mfaPasskey(a)
	if st, _ := c.json("POST", "/api/me/mfa/recovery", map[string]string{"current": pw, "passkey": b.proof(a)}); st != http.StatusUnprocessableEntity {
		t.Fatalf("another browser's proof: %d", st)
	}
}

func TestPasskeyRenameAndRemove(t *testing.T) {
	e := newMFAEnv(t, testutil.Env("REQUIRE_MFA", "all"))
	ann := e.user("ann", auth.RoleUser)
	b := newBrowser(t, e.s)
	if res := b.login("ann", pw); res.Header.Get("Location") != "/settings#settings-2fa" {
		t.Fatalf("covered sign-in: %q", res.Header.Get("Location"))
	}
	a := newAuthenticator(e)
	b.mustAddPasskey(a, map[string]string{"current": pw})
	id := passkeyIDs(t, e.s, ann.ID)[0]
	if st, _ := b.json("PATCH", fmt.Sprintf("/api/me/mfa/passkeys/%d", id), map[string]string{"name": "  Laptop  "}); st != http.StatusOK || passkeyNames(t, e.s) != "Laptop" {
		t.Fatalf("rename: %d %q", st, passkeyNames(t, e.s))
	}
	for _, bad := range []string{"", strings.Repeat("x", 65), "a‮b"} {
		if st, _ := b.json("PATCH", fmt.Sprintf("/api/me/mfa/passkeys/%d", id), map[string]string{"name": bad}); st != http.StatusUnprocessableEntity {
			t.Errorf("rename to %q: %d", bad, st)
		}
	}
	// Bob can't rename or remove Ann's.
	e.user("bob", auth.RoleUser)
	c := newBrowser(t, e.s)
	c.login("bob", pw)
	if st, _ := c.json("PATCH", fmt.Sprintf("/api/me/mfa/passkeys/%d", id), map[string]string{"name": "mine"}); st != http.StatusForbidden && st != http.StatusNotFound {
		t.Fatalf("bob renames ann's: %d", st)
	}
	// The policy keeps the last factor.
	path := fmt.Sprintf("/api/me/mfa/passkeys/%d/remove", id)
	if st, body := b.json("POST", path, map[string]string{"current": pw, "passkey": b.proof(a)}); st != http.StatusConflict {
		t.Fatalf("removing the last factor: %d %s", st, body)
	}
	secret, _ := e.setupTOTP(b, map[string]string{"passkey": b.proof(a)})
	if st, body := b.json("POST", path, map[string]string{"current": pw, "code": e.code(secret)}); st != http.StatusOK {
		t.Fatalf("remove with another factor: %d %s", st, body)
	}
	if n := len(passkeyIDs(t, e.s, ann.ID)); n != 0 {
		t.Fatalf("%d passkeys left", n)
	}
}

// Passkeys belong to password sign-in, and need a domain.
func TestPasskeySignInRefused(t *testing.T) {
	ip := testutil.NewServer(t)
	if st, body := newBrowser(t, ip).ceremony("/login/passkey/begin", nil); st != http.StatusServiceUnavailable {
		t.Fatalf("passkeys on an IP address: %d %s", st, body)
	}
	if _, body := newBrowser(t, ip).get("/login"); strings.Contains(body, `data-webauthn="login"`) {
		t.Fatal("the sign-in page offers passkeys on an IP address")
	}
	e := newMFAEnv(t)
	e.user("ann", auth.RoleUser)
	if _, body := newBrowser(t, e.s).get("/login"); !strings.Contains(body, `data-webauthn="login"`) {
		t.Fatal("no passkey button on the sign-in page")
	}
	// A disabled account's passkey doesn't sign in.
	b := newBrowser(t, e.s)
	b.mustLogin("ann")
	a := newAuthenticator(e)
	b.mustAddPasskey(a, map[string]string{"current": pw})
	if _, err := e.s.App.DB.W.Exec(`UPDATE users SET status = 'disabled' WHERE username = 'ann'`); err != nil {
		t.Fatal(err)
	}
	if st, _ := newBrowser(t, e.s).passkeyLogin(a, "/"); st != http.StatusForbidden {
		t.Fatalf("disabled account: %d", st)
	}
}

func TestPasskeyBackupFlags(t *testing.T) {
	e := newMFAEnv(t)
	e.user("ann", auth.RoleUser)
	b := newBrowser(t, e.s)
	b.mustLogin("ann")
	synced := newAuthenticator(e)
	synced.BackupEligible, synced.BackupState, synced.Counting = true, true, false
	b.mustAddPasskey(synced, map[string]string{"current": pw})

	var be, bs bool
	var count int64
	var transports string
	_ = e.s.App.DB.R.QueryRow(`SELECT backup_eligible, backup_state, sign_count, transports FROM webauthn_credentials`).Scan(&be, &bs, &count, &transports)
	if !be || !bs || count != 0 || transports != `["internal"]` {
		t.Fatalf("stored: be=%v bs=%v count=%d transports=%s", be, bs, count, transports)
	}
	if _, body := b.get("/settings"); !strings.Contains(body, `<span class="pb-icon"></span>synced</span>`) {
		t.Fatal("no synced badge")
	}
	// A synced passkey reports 0 every time: sign-ins in a row work.
	for i := range 2 {
		if status, out := newBrowser(t, e.s).passkeyLogin(synced, "/"); status != http.StatusOK {
			t.Fatalf("synced sign-in %d: %d %v", i, status, out)
		}
	}
	// A key that is neither discoverable nor synced is a security key.
	key := newAuthenticator(e)
	key.ResidentKey = false
	for range 2 {
		b.mustAddPasskey(key, map[string]string{"current": pw, "passkey": b.proof(synced)})
		key.Credentials = nil // the next one is another key
	}
	if n := passkeyNames(t, e.s); n != "Passkey,Security key,Security key 2" {
		t.Fatalf("names %q", n)
	}
	// The backup state may change, and is kept.
	synced.Credentials[0].BackupState = false
	if status, _ := newBrowser(t, e.s).passkeyLogin(synced, "/"); status != http.StatusOK {
		t.Fatalf("after the backup state changed: %d", status)
	}
	_ = e.s.App.DB.R.QueryRow(`SELECT backup_state FROM webauthn_credentials ORDER BY id LIMIT 1`).Scan(&bs)
	if bs {
		t.Fatal("backup_state not updated")
	}
	// Backup eligibility can't.
	synced.Credentials[0].BackupEligible = false
	if status, _ := newBrowser(t, e.s).passkeyLogin(synced, "/"); status != http.StatusUnauthorized {
		t.Fatalf("backup eligibility flipped: %d", status)
	}
}

// The first passkey, like the first factor of any kind, signs the user
// out elsewhere and closes those sockets; the second changes nothing.
func TestPasskeyFirstEndsOtherSessions(t *testing.T) {
	e := newMFAEnv(t)
	ann := e.user("ann", auth.RoleUser)
	k := &kickRecorder{}
	e.s.App.Accounts.SetKicker(k)
	here, there := newBrowser(t, e.s), newBrowser(t, e.s)
	here.mustLogin("ann")
	there.mustLogin("ann")
	a := newAuthenticator(e)
	codes := here.mustAddPasskey(a, map[string]string{"current": pw})
	if len(codes) != 10 || here.whoami() != "ann" || there.whoami() != "" {
		t.Fatalf("first passkey: %d codes, here %q, there %q", len(codes), here.whoami(), there.whoami())
	}
	if u, n := k.take(); len(u) != 0 || len(n) != 1 || n[0] != ann.ID {
		t.Fatalf("first passkey kicks: user %v, now %v", u, n)
	}
	there.passwordStep("ann")
	there.mfaPasskey(a)
	if again := here.mustAddPasskey(newAuthenticator(e), map[string]string{"current": pw, "passkey": here.proof(a)}); len(again) != 0 {
		t.Fatal("codes made again")
	}
	if there.whoami() != "ann" {
		t.Fatal("the second passkey ended the other session")
	}
	if u, n := k.take(); len(u)+len(n) != 0 {
		t.Fatalf("second passkey kicked: %v %v", u, n)
	}
	if f := factorsOf(t, e.s, ann.ID); f.Passkeys != 2 || f.RecoveryLeft != 10 {
		t.Fatalf("factors %+v", f)
	}
}

func TestPasskeyBeginLimit(t *testing.T) {
	e := newMFAEnv(t)
	b := newBrowser(t, e.s)
	for i := range 30 {
		if status, _ := b.ceremony("/login/passkey/begin", nil); status != http.StatusOK {
			t.Fatalf("begin %d: %d", i, status)
		}
	}
	if status, _ := b.ceremony("/login/passkey/begin", nil); status != http.StatusTooManyRequests {
		t.Fatalf("begin 31: %d, want 429", status)
	}
	// Its own budget: the password one is untouched.
	e.user("ann", auth.RoleUser)
	b.mustLogin("ann")
}
