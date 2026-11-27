package accounts

import (
	"errors"
	"github.com/Battleroid/loom/internal/clientip"
	"net/http"
	"strings"

	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/web"
)

const msgWrongLogin = "Wrong username or password."

// loginKey is the per-name failure budget's key: the submitted login,
// trimmed and lowercased (usernames and addresses match case-insensitively).
func loginKey(login string) string { return "login:" + strings.ToLower(strings.TrimSpace(login)) }

func (s *Service) loginForm(w http.ResponseWriter, r *http.Request, status int, login, next, msg string) {
	n, _ := s.store.CountUsers(r.Context())
	s.page(w, r, status, "auth/login", web.Page{Title: "Sign in", Data: map[string]any{
		"Next": next, "Username": login, "Error": msg,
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
	// Failed attempts per submitted name (not per account, so a locked name
	// doesn't reveal which address belongs to it). Each attempt takes a
	// token before hashing; a success gives it back.
	acctKey := loginKey(login)
	if ok, wait := s.lim.loginAccount.Allow(acctKey); !ok {
		s.loginForm(w, r, http.StatusTooManyRequests, login, next, "Too many attempts. Try again in "+humanWait(wait)+".")
		return
	}

	u, err := s.store.UserByLogin(ctx, login)
	if err != nil && !errors.Is(err, ErrNotFound) {
		s.lim.loginAccount.Refund(acctKey)
		s.serverError(w, r, err)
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
	if err := s.signIn(ctx, w, r, u, "password"); err != nil {
		s.serverError(w, r, err)
		return
	}
	redirect(w, r, next)
}

// logout handles POST /logout: ends this browser's session.
func (s *Service) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(s.cookieSession); err == nil {
		if err := s.sessions.Delete(r.Context(), c.Value); err != nil {
			s.serverError(w, r, err)
			return
		}
	}
	s.clearCookie(w, s.cookieSession)
	redirect(w, r, "/login")
}
