package accounts

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/web"
)

// setup is the first-run admin setup: while the users table is empty, a
// one-time token (made at startup and logged once) opens /setup, which
// creates the first admin. Once any account exists, /setup is a 404,
// whichever way the account was made (the page, the CLI or SSO).
type setup struct {
	token string // raw; compared in constant time
}

func newSetup() *setup {
	raw, _ := newSecret()
	return &setup{token: raw}
}

// SetupURL returns the first-run setup link when the server should offer
// one: password sign-in is on and no account exists. The caller logs it.
func (s *Service) SetupURL(ctx context.Context) (string, bool, error) {
	if !s.d.Cfg.PasswordLogin {
		return "", false, nil
	}
	n, err := s.store.CountUsers(ctx)
	if err != nil || n > 0 {
		return "", false, err
	}
	return s.d.Cfg.Origin() + "/setup?token=" + s.setup.token, true, nil
}

// setupOpen reports whether token opens setup now. It checks the users
// table on every request, so setup closes as soon as an account exists.
func (s *Service) setupOpen(ctx context.Context, token string) (bool, error) {
	if !s.d.Cfg.PasswordLogin || token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(s.setup.token)) != 1 {
		return false, nil
	}
	n, err := s.store.CountUsers(ctx)
	return n == 0, err
}

func (s *Service) setupForm(w http.ResponseWriter, r *http.Request, status int, token, username, email, msg string) {
	s.page(w, r, status, "auth/setup", web.Page{Title: "Set up", NoReferrer: true, Data: map[string]any{
		"Token": token, "Username": username, "Email": email, "Error": msg,
	}})
}

// setupPage handles GET /setup?token=….
func (s *Service) setupPage(w http.ResponseWriter, r *http.Request) {
	if ok, wait := s.allow(s.lim.setup, r); !ok {
		s.tooMany(w, r, wait)
		return
	}
	token := r.URL.Query().Get("token")
	open, err := s.setupOpen(r.Context(), token)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if !open {
		s.d.Errors.NotFound(w, r)
		return
	}
	s.setupForm(w, r, http.StatusOK, token, "", "", "")
}

// setupSubmit handles POST /setup: creates the first admin and signs them in.
func (s *Service) setupSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if ok, wait := s.allow(s.lim.setup, r); !ok {
		s.tooMany(w, r, wait)
		return
	}
	token := r.PostFormValue("token")
	open, err := s.setupOpen(ctx, token)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if !open {
		s.d.Errors.NotFound(w, r)
		return
	}
	username := strings.TrimSpace(r.PostFormValue("username"))
	email := strings.TrimSpace(r.PostFormValue("email"))
	password := r.PostFormValue("password")
	fail := func(msg string) { s.setupForm(w, r, http.StatusUnprocessableEntity, token, username, email, msg) }
	if err := ValidUsername(username); err != nil {
		fail("Usernames are 1–32 letters, digits, dots, dashes or underscores, starting with a letter or digit.")
		return
	}
	if email != "" {
		if email, err = NormalizeEmail(email); err != nil {
			fail("That email address doesn't look right.")
			return
		}
	}
	if err := auth.CheckPassword(password); err != nil {
		fail("Use a password of at least 10 characters.")
		return
	}
	hash, err := auth.HashPassword(ctx, password)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	// The admin's email counts as verified: they typed it at setup.
	u, err := s.store.CreateFirstAdmin(ctx, NewUser{Username: username, Email: email, EmailVerified: email != "", PasswordHash: hash}, Actor(r))
	if errors.Is(err, ErrHasUsers) {
		s.d.Errors.NotFound(w, r)
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.d.Log.InfoContext(ctx, "first admin created; setup is closed", "user", u.ID)
	if err := s.signIn(ctx, w, r, u, "setup"); err != nil {
		s.serverError(w, r, err)
		return
	}
	redirect(w, r, "/")
}

// --- invites ----------------------------------------------------------------
//
// Site invites (internal/invites) make accounts outside /setup: the invite
// page creates a password account with Store.CreateUserTx and SignIn, and
// its "Continue with SSO" button starts the OIDC flow with StartInviteSSO,
// which carries the invite token in the signed state cookie. The callback
// then provisions and links the identity here (completeInviteSSO), whatever
// LOOM_OIDC_AUTO_PROVISION says: the invite is the admin's say-so.

// ErrInviteInvalid is an invite token that is unknown, used, revoked or
// expired. The invite pages never say which.
var ErrInviteInvalid = errors.New("invite is not valid")

// InviteClaim is an invite being redeemed.
type InviteClaim struct {
	ID    string
	Kind  string // "link" or "email"
	Email string // "" none; for "email" invites, the address it was sent to
	Role  auth.Role
	Next  string // where the new user lands; "" home
}

// Invites is what accounts needs from the invite store (internal/invites).
type Invites interface {
	// ClaimTx marks the invite with this raw token used, inside tx, only
	// if it is unused, unrevoked and unexpired; ErrInviteInvalid otherwise.
	// A rolled-back tx leaves the invite as it was.
	ClaimTx(ctx context.Context, tx *sql.Tx, token string, now time.Time) (*InviteClaim, error)
	// UsedByTx records the account the claimed invite made.
	UsedByTx(ctx context.Context, tx *sql.Tx, inviteID, uid string) error
}

// SetInvites wires the invite store in (internal/app). Without it the SSO
// invite path is off.
func (s *Service) SetInvites(i Invites) { s.invites = i }

// CreateUserTx creates an account inside the caller's transaction, without
// auditing it (the caller does). It is the invite page's insert.
func (s *Store) CreateUserTx(ctx context.Context, tx *sql.Tx, nu NewUser) (string, error) {
	return createUserTx(ctx, tx, nu, s.now())
}

// SignIn starts a session for uid in this browser, recorded as a sign-in
// with method (e.g. "invite": a password session for the second-factor
// rules), and sets the cookie. The caller redirects.
func (s *Service) SignIn(w http.ResponseWriter, r *http.Request, uid, method string) error {
	u, err := s.store.User(r.Context(), uid)
	if err != nil {
		return err
	}
	return s.signIn(r.Context(), w, r, u, method)
}

// StartInviteSSO redirects to the OIDC provider like /auth/oidc/start, with
// the invite token in the signed state. The caller has checked the token.
func (s *Service) StartInviteSSO(w http.ResponseWriter, r *http.Request, token string) {
	if s.oidc == nil || s.invites == nil {
		s.d.Errors.NotFound(w, r)
		return
	}
	st := oidcState{
		State:    randomString(),
		Nonce:    randomString(),
		Verifier: oauth2.GenerateVerifier(),
		Invite:   token,
		Expires:  s.oidc.now().Add(oidcStateTTL).Unix(),
	}
	p, err := s.oidc.discover(r.Context())
	if err != nil {
		s.d.Log.Warn("oidc unavailable", "err", err)
		s.d.Errors.Error(w, r, http.StatusServiceUnavailable, s.d.Cfg.OIDC.Name+" is not reachable. Try again in a minute.")
		return
	}
	s.setCookie(w, s.cookieOIDC, s.oidc.seal(st), oidcStateTTL)
	u := s.oidc.oauth(p).AuthCodeURL(st.State, oidc.Nonce(st.Nonce), oauth2.S256ChallengeOption(st.Verifier))
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, u, http.StatusFound)
}

var errInviteGone = ssoFail(http.StatusGone, "This invite is no longer valid. Ask an admin for a new one.")

// completeInviteSSO provisions an account for an SSO identity no account
// has yet, from the invite in the state. The allowed-groups gate has
// already passed, and a known identity has signed in instead (its invite
// stays unused). The role is the invite's unless LOOM_OIDC_ADMIN_GROUPS is
// set: that mapping decides the role at every SSO sign-in, this one too.
func (s *Service) completeInviteSSO(w http.ResponseWriter, r *http.Request, st *oidcState, prof ssoProfile, role auth.Role, mapped bool) error {
	if s.invites == nil {
		return errInviteGone
	}
	ctx := r.Context()
	var uid, next string
	err := s.d.DB.Tx(ctx, func(tx *sql.Tx) error {
		now := s.store.now()
		claim, err := s.invites.ClaimTx(ctx, tx, st.Invite, now)
		if err != nil {
			return err
		}
		next = claim.Next
		nu := NewUser{Role: claim.Role}
		if mapped {
			nu.Role = role
		}
		if nu.Username, err = freeUsername(ctx, tx, prof.Username); err != nil {
			return err
		}
		// The address the invite was mailed to is proven, and so is a
		// provider's verified one. A link invite's pre-fill proves nothing.
		email, verified := "", false
		switch {
		case claim.Kind == "email" && claim.Email != "":
			email, verified = claim.Email, true
		case prof.EmailVerified && prof.Email != "":
			email, verified = prof.Email, true
		case claim.Email != "":
			email = claim.Email
		}
		if email != "" {
			var taken bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE email = ?)`, email).Scan(&taken); err != nil {
				return err
			}
			if !taken {
				nu.Email, nu.EmailVerified = email, verified
			}
		}
		if uid, err = createUserTx(ctx, tx, nu, now); err != nil {
			return err
		}
		if err := linkIdentityTx(ctx, tx, uid, prof, now); err != nil {
			return err
		}
		if err := s.invites.UsedByTx(ctx, tx, claim.ID, uid); err != nil {
			return err
		}
		a := Actor(r)
		a.ActorUserID, a.Action, a.Target = uid, "user.register", userTarget(uid)
		a.Details = map[string]any{"via": "invite", "invite": claim.ID, "role": nu.Role, "provider": prof.Provider, "subject": prof.Subject}
		if err := auditTx(ctx, tx, a, now); err != nil {
			return err
		}
		a.Action, a.Target, a.Details = "invite.redeem", "invite:"+claim.ID, map[string]any{"user": uid, "method": "sso"}
		return auditTx(ctx, tx, a, now)
	})
	switch {
	case errors.Is(err, ErrInviteInvalid):
		return errInviteGone
	case errors.Is(err, ErrIdentityTaken):
		return ssoFail(http.StatusConflict, "This "+s.d.Cfg.OIDC.Name+" account is already linked to an account here. Sign in with it instead.")
	case err != nil:
		return err
	}
	return s.ssoSignIn(w, r, uid, next)
}
