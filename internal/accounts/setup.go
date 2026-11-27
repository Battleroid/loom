package accounts

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"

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
