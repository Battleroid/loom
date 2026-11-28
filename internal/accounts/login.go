package accounts

import (
	"errors"
	"net/http"
	"strings"

	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/clientip"
	"github.com/Battleroid/loom/internal/web"
)

const msgWrongLogin = "Wrong username or password."

// loginKey is the failure budget's key: one account from one client
// address, so failures from one place never lock the account out for its
// owner somewhere else. An account's username and email resolve to the same
// user, so they share the budget. A name no account has is keyed by the
// name itself (trimmed, lowercased) on the same limiter, so it runs out on
// exactly the same schedule and the lockout can't tell the two apart.
func loginKey(u *User, login, addr string) string {
	if u != nil {
		return "login:u:" + u.ID + "|" + addr
	}
	return "login:n:" + strings.ToLower(strings.TrimSpace(login)) + "|" + addr
}

func (s *Service) loginForm(w http.ResponseWriter, r *http.Request, status int, login, next, msg string) {
	n, _ := s.store.CountUsers(r.Context())
	passkeys := s.passkeysAvailable()
	var scripts []string
	if passkeys {
		scripts = []string{"js/webauthn.js"}
	}
	s.page(w, r, status, "auth/login", web.Page{Title: "Sign in", Scripts: scripts, Data: map[string]any{
		"Passkeys": passkeys,
		"Next":     next, "Username": login, "Error": msg,
		// Wrong marks both fields invalid, never just one: the page
		// doesn't say which part was wrong.
		"Wrong":   msg == msgWrongLogin,
		"NoUsers": n == 0,
	}})
}

// loginPage handles GET /login. A signed-in visitor goes on to next.
func (s *Service) loginPage(w http.ResponseWriter, r *http.Request) {
	next := web.SafeNext(r.URL.Query().Get("next"))
	if auth.FromContext(r.Context()) != nil {
		redirect(w, r, next)
		return
	}
	s.loginForm(w, r, http.StatusOK, "", next, "")
}

// login handles POST /login. Rate limits run before any password hashing.
func (s *Service) login(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	login := strings.TrimSpace(r.PostFormValue("username"))
	password := r.PostFormValue("password")
	next := web.SafeNext(r.PostFormValue("next"))
	if len(login) > 254 {
		login = login[:254]
	}
	if !s.d.Cfg.PasswordLogin {
		s.loginForm(w, r, http.StatusForbidden, "", next, "Password sign-in is off. Use "+s.d.Cfg.OIDC.Name+".")
		return
	}
	if ok, wait := s.allow(s.lim.loginIP, r); !ok {
		s.loginForm(w, r, http.StatusTooManyRequests, login, next, "Too many attempts. Try again in "+humanWait(wait)+".")
		return
	}
	if login == "" || password == "" {
		s.loginForm(w, r, http.StatusBadRequest, login, next, msgWrongLogin)
		return
	}
	u, err := s.store.UserByLogin(ctx, login)
	if err != nil && !errors.Is(err, ErrNotFound) {
		s.serverError(w, r, err)
		return
	}
	// Failed attempts per (account, client address). Each attempt takes a
	// token before hashing, so a locked address can't keep guessing, even
	// with the right password; a success gives the budget back.
	acctKey := loginKey(u, login, clientip.LimitKey(clientip.From(ctx)))
	if ok, wait := s.lim.loginAccount.Allow(acctKey); !ok {
		s.loginForm(w, r, http.StatusTooManyRequests, login, next, "Too many attempts. Try again in "+humanWait(wait)+".")
		return
	}
	ok := false
	if u == nil || !u.HasPassword() {
		err = auth.VerifyDummy(ctx, password)
	} else {
		var rehash bool
		ok, rehash, err = auth.VerifyPassword(ctx, u.PasswordHash, password)
		if ok && rehash {
			if h, herr := auth.HashPassword(ctx, password); herr == nil {
				_ = s.store.Rehash(ctx, u.ID, h)
			}
		}
	}
	if err != nil && !errors.Is(err, auth.ErrMalformedHash) {
		s.lim.loginAccount.Refund(acctKey)
		s.serverError(w, r, err)
		return
	}
	if !ok {
		e := Actor(r)
		e.Action = "auth.login_failed"
		if u != nil {
			e.Target = userTarget(u.ID)
		}
		_ = s.store.Audit(ctx, e)
		s.loginForm(w, r, http.StatusUnauthorized, login, next, msgWrongLogin)
		return
	}
	s.lim.loginAccount.Reset(acctKey)
	// A correct password gives the address its token back: the per-address
	// limit only slows guessing, never a household of people signing in.
	s.lim.loginIP.Refund(clientip.LimitKey(clientip.From(ctx)))
	if !u.Active() {
		s.loginForm(w, r, http.StatusForbidden, login, next, "This account is disabled.")
		return
	}
	// With a second factor the password only opens the second step. The
	// password budget was given back above; the second step has its own.
	f, err := s.store.Factors(ctx, u.ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if s.mfaOffered(true) && f.Any() {
		if err := s.startMFA(ctx, w, r, u.ID, next); err != nil {
			s.serverError(w, r, err)
		}
		return
	}
	if err := s.signIn(ctx, w, r, u, "password"); err != nil {
		s.serverError(w, r, err)
		return
	}
	// LOOM_REQUIRE_MFA: a covered user without a factor sets one up first
	// (and changes a temporary password before that: web.Router).
	if s.policyCovers(u.Role) && !f.Any() {
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, web.MFASetupPage, http.StatusSeeOther)
		return
	}
	redirect(w, r, next)
}

// logout handles POST /logout: ends this browser's session and closes the
// boards it has open. Sockets are known to the sidecar by user, not by
// session, so this browser's alone can't be picked out. With no session
// left, the user's sockets close for good (4003). With sessions elsewhere,
// every board is told the user's role (4012): each socket fetches a fresh
// ticket, which this browser no longer can, while the others reconnect once.
func (s *Service) logout(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if c, err := r.Cookie(s.cookieSession); err == nil {
		if err := s.sessions.Delete(ctx, c.Value); err != nil {
			s.serverError(w, r, err)
			return
		}
	}
	s.clearCookie(w, s.cookieSession)
	if p := auth.FromContext(ctx); p != nil {
		n, err := s.sessions.Live(ctx, p.UserID)
		switch {
		case err != nil:
			s.d.Log.WarnContext(ctx, "logout: count sessions", "err", err)
			s.kickUserNow(ctx, p.UserID)
		case n == 0:
			s.kickUser(ctx, p.UserID)
		default:
			s.kickUserNow(ctx, p.UserID)
		}
	}
	redirect(w, r, "/login")
}
