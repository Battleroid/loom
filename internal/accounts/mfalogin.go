package accounts

// The second step of a password sign-in for a user with a second factor
// (ported from snap-share): GET /login/2fa shows the ways in; each factor
// verifies itself (totp.go: codes, passkey.go: passkeys) and then calls
// finishMFA, which starts the session.

import (
	"context"
	"errors"
	"net/http"

	"github.com/Battleroid/loom/internal/web"
)

// startMFA stores an mfa_login challenge for uid and sends the browser to
// the second step. Nothing about the account changes until a factor works.
func (s *Service) startMFA(ctx context.Context, w http.ResponseWriter, r *http.Request, uid, next string) error {
	if err := s.newChallenge(ctx, w, r, ChallengeMFALogin, uid, challengeData{}, web.SafeNext(next)); err != nil {
		return err
	}
	redirect(w, r, "/login/2fa")
	return nil
}

// mfaData is the second-step page.
type mfaData struct {
	Passkeys     bool // the user has a passkey or security key
	TOTP         bool // ... an authenticator app whose secret this server can read
	RecoveryLeft int
	Username     string // whose sign-in this is (the password already checked out)
	Error        string
}

// mfaPage handles GET /login/2fa.
func (s *Service) mfaPage(w http.ResponseWriter, r *http.Request) {
	s.mfaForm(w, r, http.StatusOK, "")
}

// mfaForm renders the second step for this browser's mfa_login challenge,
// or sends it back to sign in when there is none.
func (s *Service) mfaForm(w http.ResponseWriter, r *http.Request, status int, msg string) {
	ctx := r.Context()
	c, err := s.peekChallenge(ctx, r, ChallengeMFALogin)
	if err != nil {
		if !errors.Is(err, ErrNoChallenge) {
			s.serverError(w, r, err)
			return
		}
		redirect(w, r, "/login")
		return
	}
	u, err := s.store.User(ctx, c.UserID)
	if errors.Is(err, ErrNotFound) {
		redirect(w, r, "/login")
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	f, err := s.store.Factors(ctx, c.UserID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	d := mfaData{
		Passkeys: f.Passkeys > 0, TOTP: f.TOTP && s.totpReadable(ctx, c.UserID), RecoveryLeft: f.RecoveryLeft,
		Username: u.Username, Error: msg,
	}
	var scripts []string
	if d.Passkeys {
		scripts = append(scripts, "js/webauthn.js")
	}
	s.page(w, r, status, "auth/mfa", web.Page{Title: "Two-factor authentication", NoReferrer: true, Scripts: scripts, Styles: []string{"css/mfa.css"}, Data: d})
}

// finishMFA completes the second step after a factor succeeded on the
// challenge c (already taken). factor names it for the audit log: "totp",
// "recovery" or "passkey". It returns where to go.
func (s *Service) finishMFA(ctx context.Context, w http.ResponseWriter, r *http.Request, c *challenge, factor string) (string, error) {
	u, err := s.store.User(ctx, c.UserID)
	if err != nil {
		return "", err
	}
	if !u.Active() {
		return "", errDisabled
	}
	if err := s.signIn(ctx, w, r, u, "password+"+factor); err != nil {
		return "", err
	}
	if c.Next == "" {
		return "/", nil
	}
	return c.Next, nil
}

// errDisabled is a sign-in by a disabled account.
var errDisabled = &errReauth{status: http.StatusForbidden, msg: "This account is disabled."}
