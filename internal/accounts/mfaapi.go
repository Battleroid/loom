package accounts

// The two-factor settings API (/api/me/mfa/*), the routes of every factor,
// and the admin reset. The rules are snap-share's (settings pages there,
// JSON here): every change needs confirmOwner (the password and, once the
// user has one, a second factor); setup secrets wait in this browser's
// register challenge until a code from them works; the challenge is taken
// before anything is stored, and attempts are charged before codes are
// checked.

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/db"
	"github.com/Battleroid/loom/internal/web"
)

// registerMFA adds the second-factor routes. Setting a factor up works
// while LOOM_REQUIRE_MFA makes a session do that first (web.MFASetup);
// removing one and making new codes need a factor already.
func (s *Service) registerMFA(r *web.Router) {
	if s.d.Cfg.PasswordLogin {
		if _, err := s.webAuthn(); err != nil {
			s.d.Log.Warn("passkeys are unavailable: LOOM_PUBLIC_URL must name a domain, not an IP address", "err", err)
		}
	}
	r.HandleFunc("GET /login/2fa", s.mfaPage, web.Public())
	r.HandleFunc("POST /login/2fa", s.mfaCode, web.Public())
	r.HandleFunc("POST /login/2fa/passkey/begin", s.mfaPasskeyBegin, web.Public())
	r.HandleFunc("POST /login/2fa/passkey/finish", s.mfaPasskeyFinish, web.Public())
	r.HandleFunc("POST /login/passkey/begin", s.passkeyLoginBegin, web.Public())
	r.HandleFunc("POST /login/passkey/finish", s.passkeyLoginFinish, web.Public())

	r.HandleFunc("GET /api/me/mfa", s.mfaStatus, web.SignedIn(), web.MFASetup())
	r.HandleFunc("POST /api/me/mfa/reauth/passkey", s.reauthPasskeyBegin, web.SignedIn(), web.MFASetup())
	r.HandleFunc("POST /api/me/mfa/totp", s.totpBegin, web.SignedIn(), web.MFASetup())
	r.HandleFunc("POST /api/me/mfa/totp/confirm", s.totpConfirm, web.SignedIn(), web.MFASetup())
	r.HandleFunc("POST /api/me/mfa/totp/remove", s.totpRemove, web.SignedIn())
	r.HandleFunc("POST /api/me/mfa/recovery", s.recoveryNew, web.SignedIn())
	r.HandleFunc("POST /api/me/mfa/passkeys/begin", s.passkeyAddBegin, web.SignedIn(), web.MFASetup())
	r.HandleFunc("POST /api/me/mfa/passkeys/finish", s.passkeyAddFinish, web.SignedIn(), web.MFASetup())
	r.HandleFunc("PATCH /api/me/mfa/passkeys/{id}", s.passkeyRename, web.SignedIn())
	r.HandleFunc("POST /api/me/mfa/passkeys/{id}/remove", s.passkeyRemove, web.SignedIn())
}

// MFAStatus is a user's second factors as /settings and GET /api/me/mfa show them.
type MFAStatus struct {
	// Available: second factors apply to this account (it has a password
	// and password sign-in is on). Everything else is empty otherwise.
	Available    bool          `json:"available"`
	Required     bool          `json:"required"` // LOOM_REQUIRE_MFA covers the user
	TOTP         bool          `json:"totp"`
	TOTPReadable bool          `json:"totpReadable"` // the secret opens with LOOM_SECRET_KEY
	TOTPAddedAt  *time.Time    `json:"totpAddedAt"`
	Passkeys     []PasskeyInfo `json:"passkeys"`
	PasskeysOK   bool          `json:"passkeysAvailable"` // LOOM_PUBLIC_URL names a domain
	RecoveryLeft int           `json:"recoveryLeft"`
	Enabled      bool          `json:"enabled"` // a passkey or an authenticator app
}

// MFAStatus returns uid's second factors.
func (s *Service) MFAStatus(ctx context.Context, uid string) (MFAStatus, error) {
	u, err := s.store.User(ctx, uid)
	if err != nil {
		return MFAStatus{}, err
	}
	st := MFAStatus{Passkeys: []PasskeyInfo{}}
	if !s.passwordCounts(u) {
		return st, nil
	}
	st.Available, st.Required, st.PasskeysOK = true, s.policyCovers(u.Role), s.passkeysAvailable()
	f, err := s.store.Factors(ctx, uid)
	if err != nil {
		return st, err
	}
	st.TOTP, st.RecoveryLeft, st.Enabled = f.TOTP, f.RecoveryLeft, f.Any()
	if f.TOTP {
		st.TOTPReadable = s.totpReadable(ctx, uid)
		var at int64
		if err := s.d.DB.R.QueryRowContext(ctx, `SELECT created_at FROM user_totp WHERE user_id = ?`, uid).Scan(&at); err == nil {
			t := db.Time(at)
			st.TOTPAddedAt = &t
		}
	}
	if st.Passkeys, err = s.passkeyInfos(ctx, uid); err != nil {
		return st, err
	}
	return st, nil
}

func (s *Service) mfaStatusJSON(w http.ResponseWriter, r *http.Request, u *User) {
	st, err := s.MFAStatus(r.Context(), u.ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	web.JSON(w, http.StatusOK, st)
}

// mfaStatus handles GET /api/me/mfa.
func (s *Service) mfaStatus(w http.ResponseWriter, r *http.Request) {
	u, err := s.store.User(r.Context(), auth.FromContext(r.Context()).UserID)
	if err != nil {
		s.apiFail(w, r, err)
		return
	}
	s.mfaStatusJSON(w, r, u)
}

// mfaUser loads the signed-in user for a settings request, and refuses
// accounts second factors don't apply to.
func (s *Service) mfaUser(w http.ResponseWriter, r *http.Request) (*User, bool) {
	p := auth.FromContext(r.Context())
	if p == nil || p.SessionID == "" {
		s.d.Errors.Error(w, r, http.StatusForbidden, "This needs a browser session.")
		return nil, false
	}
	u, err := s.store.User(r.Context(), p.UserID)
	if err != nil {
		s.apiFail(w, r, err)
		return nil, false
	}
	if !s.d.Cfg.PasswordLogin {
		s.d.Errors.Error(w, r, http.StatusForbidden, "Password sign-in is off on this server, and two-factor authentication with it. Your single sign-on provider handles it.")
		return nil, false
	}
	if !u.HasPassword() {
		s.d.Errors.Error(w, r, http.StatusConflict, "This account signs in with single sign-on: turn on two-factor authentication there.")
		return nil, false
	}
	return u, true
}

// mfaUserProof is mfaUser plus the request's Proof (JSON).
func (s *Service) mfaUserProof(w http.ResponseWriter, r *http.Request) (*User, Proof, bool) {
	u, ok := s.mfaUser(w, r)
	if !ok {
		return nil, Proof{}, false
	}
	var pr Proof
	if err := web.DecodeJSON(r, &pr); err != nil {
		s.apiFail(w, r, err)
		return nil, Proof{}, false
	}
	return u, pr, true
}

// reauthFail answers a failed confirmOwner.
func (s *Service) reauthFail(w http.ResponseWriter, r *http.Request, err error) {
	var re *errReauth
	if errors.As(err, &re) {
		if re.status == http.StatusTooManyRequests {
			w.Header().Set("Retry-After", "60")
		}
		s.d.Errors.Error(w, r, re.status, re.msg)
		return
	}
	s.serverError(w, r, err)
}

func (s *Service) apiFail(w http.ResponseWriter, r *http.Request, err error) {
	var ae *web.APIError
	switch {
	case errors.As(err, &ae):
		s.d.Errors.Error(w, r, ae.Status, ae.Msg)
	case errors.Is(err, ErrNotFound):
		s.d.Errors.Error(w, r, http.StatusNotFound, "No such user.")
	default:
		s.serverError(w, r, err)
	}
}

// kickOthers closes the sockets of uid's other sessions after the first
// factor ended them: every board is told the user's role, and only this
// browser can still fetch a ticket.
func (s *Service) kickOthers(ctx context.Context, uid string) { s.kickUserNow(ctx, uid) }

// totpBegin handles POST /api/me/mfa/totp with a Proof. It makes a secret,
// keeps it sealed in this browser's register challenge and answers
// {"secret","uri","account"}. Nothing is stored for the user until
// totpConfirm checks a code from it, so an app already set up keeps
// working meanwhile.
func (s *Service) totpBegin(w http.ResponseWriter, r *http.Request) {
	u, pr, ok := s.mfaUserProof(w, r)
	if !ok {
		return
	}
	if err := s.confirmOwner(r, u, pr); err != nil {
		s.reauthFail(w, r, err)
		return
	}
	secret := make([]byte, totpSecretLen)
	_, _ = rand.Read(secret) // crypto/rand.Read never fails
	sealed, err := s.totpSeal.Seal(u.ID, secret)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if err := s.newChallenge(r.Context(), w, r, ChallengeRegister, u.ID, challengeData{TOTPSecret: sealed}, ""); err != nil {
		s.serverError(w, r, err)
		return
	}
	host := s.d.Cfg.PublicURL.Hostname()
	w.Header().Set("Referrer-Policy", "no-referrer")
	web.JSON(w, http.StatusOK, map[string]string{
		"secret":  totpEncoding.EncodeToString(secret),
		"uri":     totpURI(host, u.Username, secret),
		"account": host + ":" + u.Username,
	})
}

// totpConfirm handles POST /api/me/mfa/totp/confirm {"code"}: a code from
// the pending secret turns the app on. A wrong code keeps the setup, up to
// the challenge's attempt limit. The challenge is taken before anything is
// stored, so parallel confirms store it once. The first factor ends the
// other sessions and answers recovery codes, once: {"recoveryCodes"}.
func (s *Service) totpConfirm(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p := auth.FromContext(ctx)
	u, ok := s.mfaUser(w, r)
	if !ok {
		return
	}
	var in struct {
		Code string `json:"code"`
	}
	if err := web.DecodeJSON(r, &in); err != nil {
		s.apiFail(w, r, err)
		return
	}
	expired := func(msg string) { s.d.Errors.Error(w, r, http.StatusConflict, msg) }
	c, err := s.peekChallenge(ctx, r, ChallengeRegister)
	if err == nil && (c.UserID != u.ID || len(c.Data.TOTPSecret) == 0) {
		err = ErrNoChallenge // another user's, or a passkey registration
	}
	if errors.Is(err, ErrNoChallenge) {
		expired("The setup expired. Start again.")
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	secret, err := s.totpSeal.Open(u.ID, c.Data.TOTPSecret)
	if err != nil {
		expired("The setup expired. Start again.")
		return
	}
	step, good := totpMatch(secret, in.Code, s.totpNow())
	if !good {
		if err := s.chargeAttempt(ctx, w, r, ChallengeRegister); errors.Is(err, ErrNoChallenge) {
			expired("Too many wrong codes. Start again.")
			return
		} else if err != nil {
			s.serverError(w, r, err)
			return
		}
		s.d.Errors.Error(w, r, http.StatusUnprocessableEntity, "That code didn't work. Check that the time on your device is right, then try the next code.")
		return
	}
	if _, err := s.takeChallenge(ctx, w, r, ChallengeRegister); errors.Is(err, ErrNoChallenge) {
		expired("The setup expired. Start again.")
		return
	} else if err != nil {
		s.serverError(w, r, err)
		return
	}
	sealed, err := s.totpSeal.Seal(u.ID, secret)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	var codes []string
	err = s.d.DB.Tx(ctx, func(tx *sql.Tx) error {
		now := s.store.now()
		var (
			err      error
			replaced bool
		)
		if codes, err = s.firstFactorTx(ctx, tx, u.ID, p.SessionID); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM user_totp WHERE user_id = ?)`, u.ID).Scan(&replaced); err != nil {
			return err
		}
		// The setup code's step counts as used.
		if _, err := tx.ExecContext(ctx, `INSERT INTO user_totp (user_id, secret, last_step, created_at) VALUES (?, ?, ?, ?)
			ON CONFLICT (user_id) DO UPDATE SET secret = excluded.secret, last_step = excluded.last_step, created_at = excluded.created_at`,
			u.ID, sealed, step, db.Millis(now)); err != nil {
			return err
		}
		a := Actor(r)
		a.Action, a.Target = "mfa.totp_enabled", userTarget(u.ID)
		if replaced {
			a.Details = map[string]any{"replaced": true}
		}
		return auditTx(ctx, tx, a, now)
	})
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if len(codes) > 0 {
		s.kickOthers(ctx, u.ID)
	}
	web.JSON(w, http.StatusOK, map[string]any{"recoveryCodes": codes})
}

// totpRemove handles POST /api/me/mfa/totp/remove with a Proof. It is
// refused when the app is the last factor of a user LOOM_REQUIRE_MFA
// covers. Without any factor left, the recovery codes go too.
func (s *Service) totpRemove(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u, pr, ok := s.mfaUserProof(w, r)
	if !ok {
		return
	}
	if err := s.confirmOwner(r, u, pr); err != nil {
		s.reauthFail(w, r, err)
		return
	}
	err := s.d.DB.Tx(ctx, func(tx *sql.Tx) error {
		if err := s.mayRemoveFactorTx(ctx, tx, u, func(f Factors) Factors { f.TOTP = false; return f }); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM user_totp WHERE user_id = ?`, u.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		if err := dropOrphanRecoveryTx(ctx, tx, u.ID); err != nil {
			return err
		}
		a := Actor(r)
		a.Action, a.Target = "mfa.totp_removed", userTarget(u.ID)
		return auditTx(ctx, tx, a, s.store.now())
	})
	if err != nil {
		s.reauthFail(w, r, err)
		return
	}
	s.mfaStatusJSON(w, r, u)
}

// recoveryNew handles POST /api/me/mfa/recovery with a Proof: a new set of
// recovery codes, answered once ({"recoveryCodes"}); the old ones stop
// working.
func (s *Service) recoveryNew(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u, pr, ok := s.mfaUserProof(w, r)
	if !ok {
		return
	}
	if err := s.confirmOwner(r, u, pr); err != nil {
		s.reauthFail(w, r, err)
		return
	}
	f, err := s.store.Factors(ctx, u.ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if !f.Any() {
		s.d.Errors.Error(w, r, http.StatusConflict, "Recovery codes need a passkey or an authenticator app first.")
		return
	}
	codes, err := s.store.ReplaceRecoveryCodes(ctx, u.ID, Actor(r))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	web.JSON(w, http.StatusOK, map[string]any{"recoveryCodes": codes})
}

// Refusals of AdminResetMFA.
var (
	errResetOwnMFA  = &web.APIError{Status: http.StatusConflict, Msg: "Manage your own two-factor authentication in Settings."}
	errResetSession = &web.APIError{Status: http.StatusForbidden, Msg: "Resetting two-factor authentication needs an admin's browser session."}
)

// AdminResetMFA removes every second factor of the user targetID and ends
// their sessions (Store.ResetMFA) for the admin making r, then closes the
// user's sockets. The admin confirms it's them in the same request (pr):
// their password and, if they have one, their own second factor; an admin
// without a password needs a sign-in from the last 10 minutes. Their own
// account is refused. Refusals are *web.APIError with the message to show;
// an unknown user is ErrNotFound.
func (s *Service) AdminResetMFA(r *http.Request, targetID string, pr Proof) error {
	ctx := r.Context()
	p := auth.FromContext(ctx)
	if p == nil || p.SessionID == "" || !p.IsAdmin() {
		return errResetSession
	}
	if p.UserID == targetID {
		return errResetOwnMFA
	}
	if _, err := s.store.User(ctx, targetID); err != nil {
		return err
	}
	admin, err := s.store.User(ctx, p.UserID)
	if err != nil {
		return err
	}
	if err := s.confirmOwner(r, admin, pr); err != nil {
		var re *errReauth
		if errors.As(err, &re) {
			return &web.APIError{Status: re.status, Msg: re.msg}
		}
		return err
	}
	if err := s.store.ResetMFA(ctx, targetID, Actor(r)); err != nil {
		return err
	}
	s.kickUser(ctx, targetID)
	return nil
}
