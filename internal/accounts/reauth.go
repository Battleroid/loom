package accounts

// Re-authentication (ported from snap-share's reauth.go): the proof asked
// for before a sensitive change to how an account signs in.

import (
	"errors"
	"net/http"
	"time"

	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/clientip"
)

// ReauthWindow is how recent a sign-in must be to stand in for the current
// password of an account that has none (SSO only; the admin MFA reset).
const ReauthWindow = 10 * time.Minute

// Proof is what a confirm-it's-you request carries (JSON): the current
// password and, once the user has a second factor, an authenticator-app or
// recovery code, or a passkey assertion against this browser's reauth
// challenge (PublicKeyCredential.toJSON(), as a JSON string).
type Proof struct {
	Current string `json:"current"`
	Code    string `json:"code"`
	Passkey string `json:"passkey"`
}

// errReauth is a failed re-authentication; msg is for the client.
type errReauth struct {
	status int
	msg    string
}

func (e *errReauth) Error() string { return e.msg }

// recentAuth reports whether this browser's session signed in within ReauthWindow.
func (s *Service) recentAuth(r *http.Request) bool {
	p := auth.FromContext(r.Context())
	if p == nil || p.SessionID == "" {
		return false
	}
	at := s.sessions.CreatedAt(r.Context(), p.SessionID)
	return !at.IsZero() && s.sessions.now().Sub(at) <= ReauthWindow
}

// passwordCounts reports whether u's password is a way to prove who they are.
func (s *Service) passwordCounts(u *User) bool { return s.mfaOffered(u.HasPassword()) }

// confirmOwner checks that the person making a sensitive change is the
// account's owner: the current password (an account without one: a
// sign-in within ReauthWindow). A user with a second factor must also give
// one in the same request: "code" (an authenticator-app or recovery code)
// or "passkey" (an assertion with user verification against this
// browser's reauth challenge). It returns an *errReauth when they are not
// the owner.
//
// Wrong passwords spend the sign-in budget of (account, address), and
// codes the second step's budget, so neither is a way around the limits
// of POST /login and /login/2fa.
func (s *Service) confirmOwner(r *http.Request, u *User, pr Proof) error {
	ctx := r.Context()
	f, err := s.store.Factors(ctx, u.ID)
	if err != nil {
		return err
	}
	if !s.passwordCounts(u) {
		if s.recentAuth(r) {
			return nil
		}
		name := "single sign-on"
		if s.oidc != nil {
			name = s.d.Cfg.OIDC.Name
		}
		return &errReauth{http.StatusForbidden, "Sign in with " + name + " again first: this needs a sign-in from the last 10 minutes."}
	}
	if pr.Current == "" {
		return &errReauth{http.StatusUnprocessableEntity, "Enter your current password."}
	}
	key := loginKey(u, "", clientip.LimitKey(clientip.From(ctx)))
	if ok, wait := s.lim.loginAccount.Allow(key); !ok {
		return &errReauth{http.StatusTooManyRequests, "Too many attempts. Try again in " + humanWait(wait) + "."}
	}
	match, _, err := auth.VerifyPassword(ctx, u.PasswordHash, pr.Current)
	if err != nil && !errors.Is(err, auth.ErrMalformedHash) {
		s.lim.loginAccount.Refund(key)
		return err
	}
	if !match {
		return &errReauth{http.StatusUnprocessableEntity, "That is not your current password."}
	}
	s.lim.loginAccount.Reset(key)
	if f.Any() {
		return s.confirmFactor(r, u, pr)
	}
	return nil
}

// confirmFactor checks the second factor sent with a sensitive change by a
// user who has one.
func (s *Service) confirmFactor(r *http.Request, u *User, pr Proof) error {
	var err error
	switch {
	case pr.Passkey != "":
		err = s.checkPasskeyProof(r, u, pr.Passkey)
	case pr.Code != "":
		err = s.checkCodeProof(r, u, pr.Code)
	default:
		return &errReauth{http.StatusUnprocessableEntity, "Enter a code from your authenticator app or a recovery code, or use a passkey."}
	}
	var re *errReauth
	if errors.As(err, &re) {
		return re
	}
	if err != nil {
		return &errReauth{http.StatusUnprocessableEntity, "That code or passkey didn't work."}
	}
	return nil
}
