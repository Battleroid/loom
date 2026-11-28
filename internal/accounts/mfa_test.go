package accounts_test

// Second factors (ported from snap-share's mfa_test.go): TOTP and recovery
// codes as the second step of a password sign-in, the settings API, the
// policy and the admin reset.

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base32"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/testutil"
)

// totpT0 is where the tests fix the clock TOTP codes are checked against.
var totpT0 = time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)

// mfaEnv is a server whose TOTP clock the test moves along, one step per
// code, so every code is fresh and none falls out of the window.
type mfaEnv struct {
	t  *testing.T
	s  *testutil.Server
	mu sync.Mutex
	at time.Time
}

func newMFAEnv(t *testing.T, opts ...testutil.Option) *mfaEnv {
	t.Helper()
	opts = append([]testutil.Option{testutil.Host("example.com"), testutil.Env("TRUSTED_PROXIES", "127.0.0.1/32,::1/128")}, opts...)
	return mfaEnvFor(t, testutil.NewServer(t, opts...))
}

func mfaEnvFor(t *testing.T, s *testutil.Server) *mfaEnv {
	e := &mfaEnv{t: t, s: s, at: totpT0}
	s.App.Accounts.SetTOTPTime(e.at)
	return e
}

// code returns secret's code for a step no code has used yet, and moves the
// server's TOTP clock there.
func (e *mfaEnv) code(secret []byte) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.at = e.at.Add(30 * time.Second)
	e.s.App.Accounts.SetTOTPTime(e.at)
	return accounts.TOTPCode(secret, e.at)
}

// now returns secret's code for the clock's current step (already used if
// code just returned it).
func (e *mfaEnv) now(secret []byte) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return accounts.TOTPCode(secret, e.at)
}

// wrongCode is a code secret gives for no step in the window.
func (e *mfaEnv) wrongCode(secret []byte) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := 0; ; i++ {
		c := fmt.Sprintf("%06d", i)
		ok := true
		for d := -1; d <= 1; d++ {
			if accounts.TOTPCode(secret, e.at.Add(time.Duration(d)*30*time.Second)) == c {
				ok = false
			}
		}
		if ok {
			return c
		}
	}
}

func (e *mfaEnv) user(name string, role auth.Role) *accounts.User {
	return createUser(e.t, e.s, name, name+"@example.com", role)
}

// json sends body (marshalled unless it is a string or []byte) as JSON and
// returns the status and the answer.
func (b *browser) json(method, path string, body any) (int, string) {
	b.t.Helper()
	var raw []byte
	switch v := body.(type) {
	case nil:
	case string:
		raw = []byte(v)
	case []byte:
		raw = v
	default:
		var err error
		if raw, err = json.Marshal(v); err != nil {
			b.t.Fatal(err)
		}
	}
	req := b.s.Request(b.t, method, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	res, out := b.do(req)
	return res.StatusCode, out
}

func (b *browser) mustLogin(name string) {
	b.t.Helper()
	if res := b.login(name, pw); res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/" {
		b.t.Fatalf("login %s: %d %q", name, res.StatusCode, res.Header.Get("Location"))
	}
}

// setupTOTP turns on an authenticator app for b's user through the
// settings API: the current password plus proof (a factor the user has
// already). It returns the secret and the recovery codes answered (none
// when the user had a factor before).
func (e *mfaEnv) setupTOTP(b *browser, proof map[string]string) ([]byte, []string) {
	e.t.Helper()
	in := map[string]string{"current": pw}
	for k, v := range proof {
		in[k] = v
	}
	st, body := b.json("POST", "/api/me/mfa/totp", in)
	if st != http.StatusOK {
		e.t.Fatalf("begin setup: %d %s", st, body)
	}
	var setup struct{ Secret, URI, Account string }
	_ = json.Unmarshal([]byte(body), &setup)
	if !strings.HasPrefix(setup.URI, "otpauth://totp/") || !strings.Contains(setup.URI, "secret="+setup.Secret) {
		e.t.Fatalf("setup answer %s", body)
	}
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(setup.Secret)
	if err != nil || len(secret) != 20 {
		e.t.Fatalf("secret %q: %v", setup.Secret, err)
	}
	st, body = b.json("POST", "/api/me/mfa/totp/confirm", map[string]string{"code": e.code(secret)})
	if st != http.StatusOK {
		e.t.Fatalf("confirm setup: %d %s", st, body)
	}
	var out struct {
		RecoveryCodes []string `json:"recoveryCodes"`
	}
	_ = json.Unmarshal([]byte(body), &out)
	return secret, out.RecoveryCodes
}

// passwordStep signs in with the password, which must lead to the second step.
func (b *browser) passwordStep(login string) {
	b.t.Helper()
	if res := b.login(login, pw); res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/login/2fa" {
		b.t.Fatalf("password step: %d %q", res.StatusCode, res.Header.Get("Location"))
	}
}

func (b *browser) secondStep(kind, code string, mut ...func(*http.Request)) (*response, string) {
	b.t.Helper()
	return b.post("/login/2fa", url.Values{"kind": {kind}, "code": {code}}, mut...)
}

// loginCode signs b in with the password, then sends code of kind.
func (b *browser) loginCode(login, kind, code string) (*response, string) {
	b.t.Helper()
	b.passwordStep(login)
	return b.secondStep(kind, code)
}

func from(addr string) func(*http.Request) {
	return func(r *http.Request) { r.Header.Set("X-Forwarded-For", addr) }
}

// lastLoginMethod is the method of the newest auth.login audit entry.
func lastLoginMethod(t *testing.T, s *testutil.Server) string {
	t.Helper()
	var details string
	if err := s.App.DB.R.QueryRow(`SELECT details FROM audit_log WHERE action = 'auth.login' ORDER BY id DESC LIMIT 1`).Scan(&details); err != nil {
		t.Fatal(err)
	}
	var d struct {
		Method string `json:"method"`
	}
	_ = json.Unmarshal([]byte(details), &d)
	return d.Method
}

func sessionCount(t *testing.T, s *testutil.Server, uid string) int {
	t.Helper()
	var n int
	if err := s.App.DB.R.QueryRow(`SELECT count(*) FROM sessions WHERE user_id = ?`, uid).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func factorsOf(t *testing.T, s *testutil.Server, uid string) accounts.Factors {
	t.Helper()
	f, err := s.App.Accounts.Store().Factors(context.Background(), uid)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestTOTPAndRecoverySignIn(t *testing.T) {
	e := newMFAEnv(t)
	ann := e.user("ann", auth.RoleUser)
	b := newBrowser(t, e.s)
	b.mustLogin("ann")
	secret, codes := e.setupTOTP(b, nil)
	if len(codes) != 10 {
		t.Fatalf("%d recovery codes shown", len(codes))
	}

	// The password alone opens only the second step.
	c := newBrowser(t, e.s)
	c.passwordStep("ann")
	if c.whoami() != "" {
		t.Fatal("signed in after the password alone")
	}
	_, body := c.get("/login/2fa")
	if !strings.Contains(body, `name="kind" value="totp"`) || !strings.Contains(body, `name="kind" value="recovery"`) {
		t.Fatal("second step lacks the code forms")
	}
	if res, _ := c.secondStep("totp", e.wrongCode(secret)); res.StatusCode != http.StatusUnauthorized || c.whoami() != "" {
		t.Fatalf("wrong code: %d", res.StatusCode)
	}
	if countAudit(t, e.s, "auth.login_failed") != 1 {
		t.Error("wrong code not audited")
	}
	code := e.code(secret)
	if res, _ := c.secondStep("totp", code[:3]+" "+code[3:]); res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/" {
		t.Fatalf("totp: %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	if c.whoami() != "ann" || lastLoginMethod(t, e.s) != "password+totp" {
		t.Fatalf("after totp: %q, method %q", c.whoami(), lastLoginMethod(t, e.s))
	}
	// The same code doesn't work twice.
	d := newBrowser(t, e.s)
	if res, _ := d.loginCode("ann", "totp", code); res.StatusCode != http.StatusUnauthorized || d.whoami() != "" {
		t.Fatalf("reused totp code: %d", res.StatusCode)
	}

	// A recovery code works once, in any case and without the hyphens.
	r := newBrowser(t, e.s)
	if res, _ := r.loginCode("ann", "recovery", strings.ToUpper(strings.ReplaceAll(codes[0], "-", ""))); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("recovery: %d", res.StatusCode)
	}
	if r.whoami() != "ann" || lastLoginMethod(t, e.s) != "password+recovery" {
		t.Fatalf("after recovery: method %q", lastLoginMethod(t, e.s))
	}
	if f := factorsOf(t, e.s, ann.ID); f.RecoveryLeft != 9 {
		t.Errorf("%d codes left", f.RecoveryLeft)
	}
	r2 := newBrowser(t, e.s)
	if res, _ := r2.loginCode("ann", "recovery", codes[0]); res.StatusCode != http.StatusUnauthorized || r2.whoami() != "" {
		t.Fatalf("reused recovery code: %d", res.StatusCode)
	}
	// Unknown kinds and empty codes are refused.
	if res, _ := r2.secondStep("sms", "123456"); res.StatusCode != http.StatusBadRequest {
		t.Errorf("unknown kind: %d", res.StatusCode)
	}
	if res, _ := r2.secondStep("totp", ""); res.StatusCode != http.StatusBadRequest {
		t.Errorf("empty code: %d", res.StatusCode)
	}
	// Without a challenge there is nothing to finish.
	if res, _ := newBrowser(t, e.s).secondStep("totp", e.code(secret)); res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/login" {
		t.Errorf("no challenge: %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	// Recovery codes are stored hashed only.
	var plain int
	_ = e.s.App.DB.R.QueryRow(`SELECT count(*) FROM recovery_codes WHERE instr(lower(hex(code_hash)), ?) > 0`, strings.ReplaceAll(codes[1], "-", "")).Scan(&plain)
	if plain != 0 {
		t.Error("a recovery code is stored as is")
	}
}

// An mfa_login challenge is not a session anywhere.
func TestSecondStepIsAnonymous(t *testing.T) {
	e := newMFAEnv(t)
	e.user("ann", auth.RoleUser)
	b := newBrowser(t, e.s)
	b.mustLogin("ann")
	e.setupTOTP(b, nil)

	c := newBrowser(t, e.s)
	c.passwordStep("ann")
	if res, _ := c.get("/"); res.StatusCode != http.StatusSeeOther || !strings.HasPrefix(res.Header.Get("Location"), "/login") {
		t.Errorf("home: %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	if st, _ := c.json("GET", "/api/me/mfa", nil); st != http.StatusUnauthorized {
		t.Errorf("/api/me/mfa: %d", st)
	}
	// The challenge token is no session token either.
	tok := c.cookie("__Host-loom_auth_mfa_login")
	if tok == "" {
		t.Fatal("no challenge cookie")
	}
	d := newBrowser(t, e.s)
	req := e.s.Request(t, "GET", "/settings", nil)
	req.AddCookie(&http.Cookie{Name: "__Host-loom_session", Value: tok})
	if res, _ := d.do(req); res.StatusCode == http.StatusOK {
		t.Error("the challenge token works as a session")
	}
}

// The second step's budget is per (account, address), as A1 keys the
// password's: wrong codes from one address end the challenge and leave
// that address without guesses for a while, a correct password never
// refills it, and the owner elsewhere is not locked out.
func TestWrongCodesEndTheChallenge(t *testing.T) {
	e := newMFAEnv(t)
	e.user("ann", auth.RoleUser)
	b := newBrowser(t, e.s)
	b.mustLogin("ann")
	secret, _ := e.setupTOTP(b, nil)
	const attacker, owner = "203.0.113.7", "198.51.100.9"

	c := newBrowser(t, e.s)
	if res, _ := c.post("/login", url.Values{"username": {"ann"}, "password": {pw}}, from(attacker)); res.Header.Get("Location") != "/login/2fa" {
		t.Fatal("password step")
	}
	wrong := e.wrongCode(secret)
	for i := range 4 {
		if res, body := c.secondStep("totp", wrong, from(attacker)); res.StatusCode != http.StatusUnauthorized || !strings.Contains(body, "That code didn&#39;t work.") {
			t.Fatalf("wrong code %d: %d", i+1, res.StatusCode)
		}
	}
	if res, body := c.secondStep("totp", wrong, from(attacker)); res.StatusCode != http.StatusUnauthorized || !strings.Contains(body, "Too many wrong codes") {
		t.Fatalf("5th wrong code: %d", res.StatusCode)
	}
	// The challenge is gone: even the right code doesn't finish it.
	if res, _ := c.secondStep("totp", e.code(secret), from(attacker)); res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/login" || c.whoami() != "" {
		t.Fatalf("after 5 wrong codes: %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	// The password again (it is right) opens a new challenge but no new
	// guesses from this address.
	if res, _ := c.post("/login", url.Values{"username": {"ann"}, "password": {pw}}, from(attacker)); res.Header.Get("Location") != "/login/2fa" {
		t.Fatal("password step again")
	}
	if res, _ := c.secondStep("totp", e.code(secret), from(attacker)); res.StatusCode != http.StatusTooManyRequests || c.whoami() != "" {
		t.Fatalf("new challenge after 5 wrong codes: %d", res.StatusCode)
	}
	// The owner, somewhere else, signs in.
	o := newBrowser(t, e.s)
	if res, _ := o.post("/login", url.Values{"username": {"ann"}, "password": {pw}}, from(owner)); res.Header.Get("Location") != "/login/2fa" {
		t.Fatal("owner's password step")
	}
	if res, _ := o.secondStep("totp", e.code(secret), from(owner)); res.StatusCode != http.StatusSeeOther || o.whoami() != "ann" {
		t.Fatalf("owner locked out by a stranger's codes: %d", res.StatusCode)
	}
}

func TestSecondStepIsSingleUse(t *testing.T) {
	e := newMFAEnv(t)
	t.Run("parallel finishes of one challenge", func(t *testing.T) {
		u := e.user("ann", auth.RoleUser)
		b := newBrowser(t, e.s)
		b.mustLogin("ann")
		_, codes := e.setupTOTP(b, nil)
		c := newBrowser(t, e.s)
		c.passwordStep("ann")
		tok := c.cookie("__Host-loom_auth_mfa_login")
		before := sessionCount(t, e.s, u.ID)
		var (
			wg    sync.WaitGroup
			mu    sync.Mutex
			wins  int
			start = make(chan struct{})
		)
		// Every request carries the challenge cookie (no jar to clear it).
		plain := &http.Client{Transport: c.c.Transport, CheckRedirect: c.c.CheckRedirect}
		for i := range 5 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				req := e.s.Request(t, "POST", "/login/2fa", strings.NewReader(url.Values{"kind": {"recovery"}, "code": {codes[i]}}.Encode()))
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				req.AddCookie(&http.Cookie{Name: "__Host-loom_auth_mfa_login", Value: tok})
				<-start
				res, err := plain.Do(req)
				if err != nil {
					return
				}
				_ = res.Body.Close()
				if res.StatusCode == http.StatusSeeOther && res.Header.Get("Location") == "/" {
					mu.Lock()
					wins++
					mu.Unlock()
				}
			}()
		}
		close(start)
		wg.Wait()
		if wins != 1 || sessionCount(t, e.s, u.ID) != before+1 {
			t.Fatalf("%d finishes, %d new sessions; want 1", wins, sessionCount(t, e.s, u.ID)-before)
		}
	})
	race := func(t *testing.T, name string, kind func(secret []byte, codes []string) (string, string)) {
		u := e.user(name, auth.RoleUser)
		b := newBrowser(t, e.s)
		b.mustLogin(name)
		secret, codes := e.setupTOTP(b, nil)
		k, code := kind(secret, codes)
		before := sessionCount(t, e.s, u.ID)
		var browsers []*browser
		for range 5 {
			c := newBrowser(t, e.s)
			c.passwordStep(name)
			browsers = append(browsers, c)
		}
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i, c := range browsers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				req := e.s.Request(t, "POST", "/login/2fa", strings.NewReader(url.Values{"kind": {k}, "code": {code}}.Encode()))
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				req.Header.Set("X-Forwarded-For", fmt.Sprintf("192.0.2.%d", i+1))
				<-start
				if res, err := c.c.Do(req); err == nil {
					_ = res.Body.Close()
				}
			}()
		}
		close(start)
		wg.Wait()
		if n := sessionCount(t, e.s, u.ID) - before; n != 1 {
			t.Fatalf("one %s code gave %d sessions", k, n)
		}
	}
	t.Run("one totp step from parallel challenges", func(t *testing.T) {
		race(t, "bob", func(secret []byte, _ []string) (string, string) { return "totp", e.code(secret) })
	})
	t.Run("one recovery code from parallel challenges", func(t *testing.T) {
		race(t, "cat", func(_ []byte, codes []string) (string, string) { return "recovery", codes[0] })
	})
}

// The first factor signs the user out everywhere else; this browser stays.
func TestFirstFactorEndsOtherSessions(t *testing.T) {
	e := newMFAEnv(t)
	u := e.user("ann", auth.RoleUser)
	b, other := newBrowser(t, e.s), newBrowser(t, e.s)
	b.mustLogin("ann")
	other.mustLogin("ann")
	secret, _ := e.setupTOTP(b, nil)
	if b.whoami() != "ann" || other.whoami() != "" || sessionCount(t, e.s, u.ID) != 1 {
		t.Fatalf("after the first factor: this %q, other %q, %d sessions", b.whoami(), other.whoami(), sessionCount(t, e.s, u.ID))
	}
	// A second factor later doesn't.
	other.passwordStep("ann")
	other.secondStep("totp", e.code(secret))
	e.setupTOTP(b, map[string]string{"code": e.code(secret)})
	if other.whoami() != "ann" {
		t.Fatal("replacing the app signed the other session out")
	}
}

// A setup in progress never replaces a working secret: until a code from
// the new one confirms it, the old app keeps working.
func TestSetupNeverReplacesAWorkingSecret(t *testing.T) {
	e := newMFAEnv(t)
	e.user("ann", auth.RoleUser)
	b := newBrowser(t, e.s)
	b.mustLogin("ann")
	secret, _ := e.setupTOTP(b, nil)
	if st, body := b.json("POST", "/api/me/mfa/totp", map[string]string{"current": pw}); st != http.StatusUnprocessableEntity {
		t.Fatalf("replacing without the factor: %d %s", st, body)
	}
	if st, _ := b.json("POST", "/api/me/mfa/totp", map[string]string{"current": pw, "code": e.code(secret)}); st != http.StatusOK {
		t.Fatalf("begin replace: %d", st)
	}
	c := newBrowser(t, e.s)
	if res, _ := c.loginCode("ann", "totp", e.code(secret)); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("old app during a pending setup: %d", res.StatusCode)
	}
	// Wrong codes end the pending setup after five.
	for range 5 {
		if st, _ := b.json("POST", "/api/me/mfa/totp/confirm", map[string]string{"code": "000000"}); st != http.StatusUnprocessableEntity {
			t.Fatalf("wrong confirm: %d", st)
		}
	}
	if st, _ := b.json("POST", "/api/me/mfa/totp/confirm", map[string]string{"code": "000000"}); st != http.StatusConflict {
		t.Fatalf("6th wrong confirm: %d", st)
	}
	if st, _ := b.json("POST", "/api/me/mfa/totp/confirm", map[string]string{"code": "000000"}); st != http.StatusConflict {
		t.Fatalf("confirm after the setup ended: %d", st)
	}
}

// Disabling the app needs the password and a second factor.
func TestRemoveTOTP(t *testing.T) {
	e := newMFAEnv(t)
	u := e.user("ann", auth.RoleUser)
	b := newBrowser(t, e.s)
	b.mustLogin("ann")
	secret, codes := e.setupTOTP(b, nil)
	for _, tc := range []struct {
		name string
		in   map[string]string
		want int
	}{
		{"nothing", map[string]string{}, http.StatusUnprocessableEntity},
		{"password only", map[string]string{"current": pw}, http.StatusUnprocessableEntity},
		{"wrong password", map[string]string{"current": "not the password", "code": e.code(secret)}, http.StatusUnprocessableEntity},
		{"wrong code", map[string]string{"current": pw, "code": e.wrongCode(secret)}, http.StatusUnprocessableEntity},
	} {
		if st, body := b.json("POST", "/api/me/mfa/totp/remove", tc.in); st != tc.want {
			t.Errorf("%s: %d %s", tc.name, st, body)
		}
	}
	if !factorsOf(t, e.s, u.ID).TOTP {
		t.Fatal("removed without re-authentication")
	}
	if st, body := b.json("POST", "/api/me/mfa/totp/remove", map[string]string{"current": pw, "code": codes[0]}); st != http.StatusOK {
		t.Fatalf("remove with a recovery code: %d %s", st, body)
	}
	if f := factorsOf(t, e.s, u.ID); f.Any() || f.RecoveryLeft != 0 {
		t.Fatalf("after removal: %+v", f)
	}
	// The password alone signs in again.
	newBrowser(t, e.s).mustLogin("ann")
}

func TestNewRecoveryCodes(t *testing.T) {
	e := newMFAEnv(t)
	e.user("ann", auth.RoleUser)
	b := newBrowser(t, e.s)
	b.mustLogin("ann")
	if st, _ := b.json("POST", "/api/me/mfa/recovery", map[string]string{"current": pw}); st != http.StatusConflict {
		t.Fatalf("codes without a factor: %d", st)
	}
	secret, old := e.setupTOTP(b, nil)
	st, body := b.json("POST", "/api/me/mfa/recovery", map[string]string{"current": pw, "code": e.code(secret)})
	var out struct {
		RecoveryCodes []string `json:"recoveryCodes"`
	}
	_ = json.Unmarshal([]byte(body), &out)
	if st != http.StatusOK || len(out.RecoveryCodes) != 10 {
		t.Fatalf("new codes: %d %s", st, body)
	}
	if res, _ := newBrowser(t, e.s).loginCode("ann", "recovery", old[0]); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("an old code after new ones: %d", res.StatusCode)
	}
	if res, _ := newBrowser(t, e.s).loginCode("ann", "recovery", out.RecoveryCodes[0]); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("a new code: %d", res.StatusCode)
	}
}

// Codes sent as proof share the second step's rules: each works once.
func TestConfirmOwnerWith2FA(t *testing.T) {
	e := newMFAEnv(t)
	e.user("ann", auth.RoleUser)
	b := newBrowser(t, e.s)
	b.mustLogin("ann")
	secret, codes := e.setupTOTP(b, nil)
	change := func(in map[string]string) int {
		st, _ := b.json("POST", "/api/me/mfa/recovery", in)
		return st
	}
	if code := change(map[string]string{"current": pw, "code": e.code(secret)}); code != http.StatusOK {
		t.Errorf("password and code: %d", code)
	}
	if code := change(map[string]string{"current": pw, "code": e.now(secret)}); code != http.StatusUnprocessableEntity {
		t.Errorf("the same code again: %d", code)
	}
	_ = codes
}

// Second factors belong to password sign-in: an SSO-only account and a
// server without password sign-in have none to manage.
func TestMFAOnlyForPasswords(t *testing.T) {
	e := newMFAEnv(t)
	sso := e.s.CreateUser(t, "sam", auth.RoleUser)
	c := &browser{t: t, s: e.s, c: e.s.SignIn(t, sso.ID)}
	if st, body := c.json("POST", "/api/me/mfa/totp", map[string]string{}); st != http.StatusConflict {
		t.Errorf("SSO account setting up TOTP: %d %s", st, body)
	}
	if _, body := c.get("/settings"); !strings.Contains(body, "turn on two-factor authentication there") || strings.Contains(body, "data-mfa ") {
		t.Error("SSO account's settings show the two-factor section")
	}
}

// LOOM_REQUIRE_MFA=admins: an admin's password session sets a factor up
// before anything else works; users are not covered, and SSO sessions
// leave it to the provider.
func TestRequireMFAAdmins(t *testing.T) {
	e := newMFAEnv(t, testutil.Env("REQUIRE_MFA", "admins"))
	adm := e.user("root", auth.RoleAdmin)
	e.user("ann", auth.RoleUser)
	newBrowser(t, e.s).mustLogin("ann") // not covered

	b := newBrowser(t, e.s)
	if res := b.login("root", pw); res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/settings#settings-2fa" {
		t.Fatalf("admin sign-in: %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	if res, _ := b.get("/"); res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/settings#settings-2fa" {
		t.Fatalf("home during setup: %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	if st, _ := b.json("GET", "/api/admin/users", nil); st != http.StatusForbidden {
		t.Fatalf("admin API during setup: %d", st)
	}
	if res, body := b.get("/settings"); res.StatusCode != http.StatusOK || !strings.Contains(body, "data-mfa-required") {
		t.Fatalf("settings during setup: %d", res.StatusCode)
	}
	// The last factor can't go while the policy covers the user.
	secret, codes := e.setupTOTP(b, nil)
	if res, _ := b.get("/"); res.StatusCode != http.StatusOK {
		t.Fatalf("home after setup: %d", res.StatusCode)
	}
	if st, body := b.json("POST", "/api/me/mfa/totp/remove", map[string]string{"current": pw, "code": e.code(secret)}); st != http.StatusConflict {
		t.Fatalf("removing the last factor: %d %s", st, body)
	}
	_ = codes
	// An SSO session of an admin is not held.
	var raw string
	if err := e.s.App.DB.Tx(context.Background(), func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM user_totp WHERE user_id = ?`, adm.ID); err != nil {
			return err
		}
		var err error
		raw, err = e.s.App.Accounts.Sessions().CreateVia(context.Background(), tx, adm.ID, "", "test", accounts.MethodSSO)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	s := newBrowser(t, e.s)
	u, _ := url.Parse(e.s.URL)
	s.c.Jar.SetCookies(u, []*http.Cookie{{Name: e.s.App.Accounts.SessionCookie(), Value: raw, Path: "/", Secure: true}})
	if res, _ := s.get("/"); res.StatusCode != http.StatusOK {
		t.Fatalf("SSO session of an admin without a factor: %d", res.StatusCode)
	}
	if res, _ := b.get("/"); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("password session after the factor went: %d", res.StatusCode)
	}
}

// The admin reset: the admin confirms it's them, the user's factors and
// sessions go, and the password alone signs them in again.
func TestAdminResetMFA(t *testing.T) {
	e := newMFAEnv(t)
	adm := e.user("root", auth.RoleAdmin)
	ann := e.user("ann", auth.RoleUser)
	a := newBrowser(t, e.s)
	a.mustLogin("ann")
	e.setupTOTP(a, nil)
	b := newBrowser(t, e.s)
	b.mustLogin("root")
	path := "/api/admin/users/" + ann.ID + "/mfa/reset"
	k := &kickRecorder{}
	e.s.App.Accounts.SetKicker(k)

	if st, _ := b.json("POST", path, map[string]string{"current": "not the password"}); st != http.StatusUnprocessableEntity {
		t.Fatalf("reset with a wrong password: %d", st)
	}
	if st, _ := b.json("POST", "/api/admin/users/"+adm.ID+"/mfa/reset", map[string]string{"current": pw}); st != http.StatusConflict {
		t.Fatalf("reset of one's own: %d", st)
	}
	if st, _ := a.json("POST", path, map[string]string{"current": pw}); st != http.StatusForbidden {
		t.Fatalf("reset by a user: %d", st)
	}
	st, body := b.json("POST", path, map[string]string{"current": pw})
	if st != http.StatusOK || !strings.Contains(body, `"mfa":{"enabled":false`) {
		t.Fatalf("reset: %d %s", st, body)
	}
	if f := factorsOf(t, e.s, ann.ID); f.Any() || f.RecoveryLeft != 0 || sessionCount(t, e.s, ann.ID) != 0 {
		t.Fatalf("after reset: %+v, %d sessions", f, sessionCount(t, e.s, ann.ID))
	}
	if a.whoami() != "" || countAudit(t, e.s, "user.mfa_reset") != 1 {
		t.Fatal("still signed in, or not audited")
	}
	if u, n := k.take(); len(u) != 1 || u[0] != ann.ID || len(n) != 0 {
		t.Fatalf("reset kicks: user %v, now %v", u, n)
	}
	newBrowser(t, e.s).mustLogin("ann")
	if _, body := b.get("/admin/users"); !strings.Contains(body, `data-mfa-state="off"`) {
		t.Error("admin list doesn't show the state")
	}
}

// With LOOM_PASSWORD_LOGIN=false there are no second factors: the settings
// hide them, the API refuses, and passkey sign-in is off.
func TestMFAOffWithoutPasswordLogin(t *testing.T) {
	s, _ := ssoServer(t, testutil.Host("example.com"), testutil.Env("PASSWORD_LOGIN", "false"))
	u := createUser(t, s, "ann", "ann@example.com", auth.RoleUser)
	b := &browser{t: t, s: s, c: s.SignIn(t, u.ID)}
	if _, body := b.get("/settings"); strings.Contains(body, "data-mfa") || strings.Contains(body, "settings-2fa") {
		t.Error("settings show two-factor authentication")
	}
	if st, _ := b.json("POST", "/api/me/mfa/totp", map[string]string{"current": pw}); st != http.StatusForbidden {
		t.Errorf("TOTP setup: %d", st)
	}
	if st, _ := newBrowser(t, s).ceremony("/login/passkey/begin", nil); st != http.StatusForbidden {
		t.Errorf("passkey sign-in: %d", st)
	}
	if _, body := newBrowser(t, s).get("/login"); strings.Contains(body, "data-webauthn") {
		t.Error("the sign-in page offers passkeys")
	}
}
