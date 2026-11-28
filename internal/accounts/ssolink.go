package accounts

// Linking and unlinking an SSO account from /settings (ported from
// snap-share). A signed-in user proves it is them (confirmOwner: the
// password and a second factor, or a recent sign-in for an account with no
// password), goes to the provider with a "link" state, and the callback
// attaches the identity to their own account. An identity that already
// belongs to someone else is refused, never moved.

import (
	"context"
	"database/sql"
	"errors"
	"net/http"

	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/web"
)

const intentLink = "link"

func (s *Service) registerSSOLink(r *web.Router) {
	r.HandleFunc("POST /api/me/sso/link", s.ssoLinkStart, web.SignedIn())
	r.HandleFunc("POST /api/me/sso/unlink", s.ssoUnlink, web.SignedIn())
}

// ssoUserProof loads the signed-in browser session's user and the request's
// Proof, and checks it with confirmOwner.
// The body is {"current"?,"code"?,"passkey"?,"provider"?}; provider is only
// read by unlink.
func (s *Service) ssoUserProof(w http.ResponseWriter, r *http.Request) (*User, *auth.Principal, string, bool) {
	p := auth.FromContext(r.Context())
	if p == nil || p.SessionID == "" {
		s.d.Errors.Error(w, r, http.StatusForbidden, "This needs a browser session.")
		return nil, nil, "", false
	}
	var in struct {
		Proof
		Provider string `json:"provider"`
	}
	if err := web.DecodeJSON(r, &in); err != nil {
		s.apiFail(w, r, err)
		return nil, nil, "", false
	}
	u, err := s.store.User(r.Context(), p.UserID)
	if err != nil {
		s.apiFail(w, r, err)
		return nil, nil, "", false
	}
	if err := s.confirmOwner(r, u, in.Proof); err != nil {
		s.reauthFail(w, r, err)
		return nil, nil, "", false
	}
	return u, p, in.Provider, true
}

// ssoLinkStart handles POST /api/me/sso/link with a Proof: it answers
// {"url"}, the provider's authorize URL, and sets the state cookie with the
// link intent bound to this user and session. The browser goes there next.
func (s *Service) ssoLinkStart(w http.ResponseWriter, r *http.Request) {
	if s.oidc == nil {
		s.d.Errors.Error(w, r, http.StatusNotFound, "Single sign-on isn't set up on this server.")
		return
	}
	if ok, wait := s.allow(s.lim.oidc, r); !ok {
		s.tooMany(w, r, wait)
		return
	}
	u, p, _, ok := s.ssoUserProof(w, r)
	if !ok {
		return
	}
	ids, err := s.store.Identities(r.Context(), u.ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	for _, id := range ids {
		if id.Provider == s.oidc.issuer {
			s.d.Errors.Error(w, r, http.StatusConflict, "Your account already has a "+s.d.Cfg.OIDC.Name+" account linked. Unlink it first.")
			return
		}
	}
	url, err := s.beginOIDC(w, r, oidcState{Intent: intentLink, User: u.ID, Session: p.SessionID})
	if err != nil {
		s.oidcUnavailable(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	web.JSON(w, http.StatusOK, map[string]string{"url": url})
}

// completeLink finishes a link: the callback must come back on the session
// that started it, and the identity must be free (or already this user's).
func (s *Service) completeLink(w http.ResponseWriter, r *http.Request, st *oidcState, prof ssoProfile) error {
	ctx := r.Context()
	name := s.d.Cfg.OIDC.Name
	p := auth.FromContext(ctx)
	if p == nil || st.User == "" || p.UserID != st.User || p.SessionID != st.Session {
		return ssoFail(http.StatusForbidden, "Linking "+name+" was started by another sign-in. Start again from your settings.")
	}
	if cfg := s.d.Cfg.OIDC; len(cfg.AllowedGroups) > 0 && !intersects(prof.Groups, cfg.AllowedGroups) {
		return ssoFail(http.StatusForbidden, "Your "+name+" account is not in a group that may use loom.")
	}
	ident, err := s.store.IdentityBySubject(ctx, prof.Provider, prof.Subject)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	if ident != nil && ident.UserID != p.UserID {
		return ssoFail(http.StatusConflict, "That "+name+" account is already linked to another account here.")
	}
	err = s.d.DB.Tx(ctx, func(tx *sql.Tx) error {
		now := s.store.now()
		if ident != nil {
			return updateIdentityTx(ctx, tx, ident.ID, prof, now)
		}
		if err := linkIdentityTx(ctx, tx, p.UserID, prof, now); err != nil {
			return err
		}
		a := Actor(r)
		a.Action, a.Target = "sso.link", userTarget(p.UserID)
		a.Details = map[string]any{"provider": prof.Provider, "subject": prof.Subject, "by": "settings"}
		return auditTx(ctx, tx, a, now)
	})
	if errors.Is(err, ErrIdentityTaken) {
		return ssoFail(http.StatusConflict, "Your account already has a "+name+" account linked. Unlink it first.")
	}
	if err != nil {
		return err
	}
	redirect(w, r, "/settings?sso=linked")
	return nil
}

// ErrLastSignIn refuses to unlink the only way an account signs in.
var ErrLastSignIn = errors.New("accounts: the only way to sign in")

// ssoUnlink handles POST /api/me/sso/unlink {"provider"?, Proof}: the
// identity from that provider (the configured one when empty) is removed,
// if the account still signs in another way (a password while password
// sign-in is on, or another identity). 204; 404 when nothing is linked;
// 409 for the last way in.
func (s *Service) ssoUnlink(w http.ResponseWriter, r *http.Request) {
	u, _, provider, ok := s.ssoUserProof(w, r)
	if !ok {
		return
	}
	if provider == "" && s.oidc != nil {
		provider = s.oidc.issuer
	}
	err := s.unlinkIdentity(r.Context(), u, provider, Actor(r))
	switch {
	case errors.Is(err, ErrNotFound):
		s.d.Errors.Error(w, r, http.StatusNotFound, "No single sign-on account is linked.")
	case errors.Is(err, ErrLastSignIn):
		s.d.Errors.Error(w, r, http.StatusConflict, "This is the only way your account signs in. Set a password, or link another account, before you unlink it.")
	case err != nil:
		s.serverError(w, r, err)
	default:
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
	}
}

// unlinkIdentity removes u's identity from provider, unless it is the
// account's only way to sign in (ErrLastSignIn). ErrNotFound when there is
// none.
func (s *Service) unlinkIdentity(ctx context.Context, u *User, provider string, actor AuditEntry) error {
	return s.d.DB.Tx(ctx, func(tx *sql.Tx) error {
		var id int64
		err := tx.QueryRowContext(ctx, `SELECT id FROM user_identities WHERE user_id = ? AND provider = ?`, u.ID, provider).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		var others int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM user_identities WHERE user_id = ? AND id != ?`, u.ID, id).Scan(&others); err != nil {
			return err
		}
		if others == 0 && !s.passwordCounts(u) {
			return ErrLastSignIn
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM user_identities WHERE id = ?`, id); err != nil {
			return err
		}
		actor.Action, actor.Target = "sso.unlink", userTarget(u.ID)
		actor.Details = map[string]any{"provider": provider}
		return auditTx(ctx, tx, actor, s.store.now())
	})
}
