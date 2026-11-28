// Package accounts implements user accounts: password and SSO (OIDC)
// sign-in, browser sessions, the first-run admin setup and the audit log.
// Service is the request Authenticator.
package accounts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/clientip"
	"github.com/Battleroid/loom/internal/config"
	"github.com/Battleroid/loom/internal/db"
	"github.com/Battleroid/loom/internal/ratelimit"
	"github.com/Battleroid/loom/internal/web"
)

// Deps are the service's dependencies.
type Deps struct {
	Cfg    *config.Config
	Log    *slog.Logger
	DB     *db.DB
	Render *web.Renderer
	Errors *web.ErrorPages

	// OIDCClient is the HTTP client for the OIDC provider. Nil uses a client
	// with timeouts. Tests pass the stub provider's client.
	OIDCClient *http.Client
}

// Service is the accounts feature: the Authenticator plus its routes.
type Service struct {
	d        Deps
	store    *Store
	sessions *Sessions
	oidc     *oidcFlow // nil when SSO is not configured
	setup    *setup
	lim      limits
	kick     Kicker  // nil until SetKicker
	invites  Invites // nil until SetInvites (setup.go)

	totpSeal *auth.Sealer              // authenticator-app secrets at rest (totp.go)
	totpAt   atomic.Pointer[time.Time] // nil: codes are checked against the clock; tests fix it

	cookieSession, cookieOIDC, cookieAuthPrefix string
}

type limits struct {
	loginIP      *ratelimit.Limiter // attempts per client address
	loginAccount *ratelimit.Limiter // failed attempts per (account, address); unknown names per (name, address)
	oidc         *ratelimit.Limiter
	setup        *ratelimit.Limiter
	// mfa: second-factor codes per (account, client address), like
	// loginAccount but its own budget: only a good factor resets it, never
	// the password step.
	mfa          *ratelimit.Limiter
	passkeyBegin *ratelimit.Limiter // passkey ceremonies started, per client address
}

// New builds the service. Call Register to add its routes.
func New(d Deps) (*Service, error) {
	s := &Service{
		d:        d,
		store:    NewStore(d.DB),
		sessions: NewSessions(d.DB),
		lim: limits{
			loginIP:      ratelimit.New(10, time.Minute, 10),
			loginAccount: ratelimit.New(5, 15*time.Minute, 5),
			oidc:         ratelimit.New(20, time.Minute, 20),
			setup:        ratelimit.New(10, time.Minute, 10),
			mfa:          ratelimit.New(5, 15*time.Minute, 5),
			passkeyBegin: ratelimit.New(30, time.Minute, 30),
		},
	}
	prefix := ""
	if d.Cfg.Secure() {
		prefix = "__Host-" // requires Secure, Path=/ and no Domain
	}
	s.cookieSession, s.cookieOIDC, s.cookieAuthPrefix = prefix+"loom_session", prefix+"loom_oidc", prefix+"loom_auth_"
	var err error
	if s.totpSeal, err = auth.NewSealer(totpSealLabel, d.Cfg.SecretKey); err != nil {
		return nil, err
	}
	if d.Cfg.OIDC.Enabled() {
		var err error
		if s.oidc, err = newOIDCFlow(d.Cfg, d.OIDCClient); err != nil {
			return nil, err
		}
		if d.Cfg.OIDC.AutoProvision && len(d.Cfg.OIDC.AllowedGroups) == 0 {
			d.Log.Warn("LOOM_OIDC_AUTO_PROVISION is on and LOOM_OIDC_ALLOWED_GROUPS is empty: every account the provider has can create a loom account by signing in",
				"provider", d.Cfg.OIDC.Name)
		}
	}
	s.setup = newSetup()
	return s, nil
}

// Kicker is what accounts needs from the sync kicker (share.Kicker), which
// is built after this service: close a user's sockets everywhere (User),
// or tell every board their role as it is now (UserNow).
type Kicker interface {
	User(ctx context.Context, userID string)
	UserNow(ctx context.Context, userID string)
}

// SetKicker wires the sync kicker in (internal/app). Until then, and with
// nil, nothing is kicked.
func (s *Service) SetKicker(k Kicker) { s.kick = k }

func (s *Service) kickUser(ctx context.Context, uid string) {
	if s.kick != nil {
		s.kick.User(ctx, uid)
	}
}

func (s *Service) kickUserNow(ctx context.Context, uid string) {
	if s.kick != nil {
		s.kick.UserNow(ctx, uid)
	}
}

// SetSessionCookie sets the session cookie to raw, a value from
// Sessions.Create (a password change rotates the session this way).
func (s *Service) SetSessionCookie(w http.ResponseWriter, raw string) {
	s.setCookie(w, s.cookieSession, raw, SessionAbsolute)
}

// Store returns the account store.
func (s *Service) Store() *Store { return s.store }

// Sessions returns the session store.
func (s *Service) Sessions() *Sessions { return s.sessions }

// SessionCookie is the session cookie's name (__Host-loom_session on https).
func (s *Service) SessionCookie() string { return s.cookieSession }

// OIDCEnabled reports whether SSO is configured.
func (s *Service) OIDCEnabled() bool { return s.oidc != nil }

// Register adds the accounts routes.
func (s *Service) Register(r *web.Router) {
	r.HandleFunc("GET /login", s.loginPage, web.Public())
	r.HandleFunc("POST /login", s.login, web.Public())
	r.HandleFunc("POST /logout", s.logout, web.Public(), web.PasswordChange())
	r.HandleFunc("GET /setup", s.setupPage, web.Public(), web.Redact())
	r.HandleFunc("POST /setup", s.setupSubmit, web.Public(), web.Redact())
	r.HandleFunc("GET /auth/oidc/start", s.oidcStart, web.Public())
	r.HandleFunc("GET /auth/oidc/callback", s.oidcCallback, web.Public(), web.Redact())
	s.registerMFA(r)
	s.registerSSOLink(r)
}

// Run does the background work until ctx ends: it writes batched
// session last-seen times every minute and sweeps dead sessions hourly.
func (s *Service) Run(ctx context.Context) {
	flush := time.NewTicker(time.Minute)
	sweep := time.NewTicker(time.Hour)
	defer flush.Stop()
	defer sweep.Stop()
	for {
		select {
		case <-ctx.Done():
			if err := s.sessions.Flush(context.WithoutCancel(ctx)); err != nil {
				s.d.Log.Warn("session flush", "err", err)
			}
			return
		case <-flush.C:
			if err := s.sessions.Flush(ctx); err != nil {
				s.d.Log.Warn("session flush", "err", err)
			}
		case <-sweep.C:
			if err := s.sessions.Sweep(ctx); err != nil {
				s.d.Log.Warn("session sweep", "err", err)
			}
			if err := s.sweepChallenges(ctx); err != nil {
				s.d.Log.Warn("challenge sweep", "err", err)
			}
		}
	}
}

// Authenticate implements auth.Authenticator with the session cookie.
func (s *Service) Authenticate(r *http.Request) (*auth.Principal, error) {
	c, err := r.Cookie(s.cookieSession)
	if err != nil || c.Value == "" {
		return nil, nil
	}
	p, si, err := s.sessions.lookup(r.Context(), c.Value)
	if errors.Is(err, ErrNotFound) {
		return nil, nil // a stale or unknown cookie is just anonymous
	}
	if p != nil && !s.d.Cfg.PasswordLogin {
		p.MustChangePassword = false // it could never be changed: passwords are off
	}
	// LOOM_REQUIRE_MFA covers password sessions only: an SSO sign-in
	// leaves the second factor to the provider, and a passkey sign-in is
	// one. Decided per request from the factor tables.
	if p != nil && s.mfaOffered(si.HasPassword) && si.Method == MethodPassword && !si.HasMFA && s.policyCovers(p.Role) {
		p.MustEnrollMFA = true
	}
	return p, err
}

// allow takes a token from l for the client address.
func (s *Service) allow(l *ratelimit.Limiter, r *http.Request) (bool, time.Duration) {
	return l.Allow(clientip.LimitKey(clientip.From(r.Context())))
}

func (s *Service) tooMany(w http.ResponseWriter, r *http.Request, wait time.Duration) {
	w.Header().Set("Retry-After", fmt.Sprint(int(wait.Seconds())+1))
	s.d.Errors.Error(w, r, http.StatusTooManyRequests, "Too many attempts. Try again in "+humanWait(wait)+".")
}

// Cookies are Secure whenever the public URL is https (always in
// production; __Host- names then require it).
func (s *Service) setCookie(w http.ResponseWriter, name, value string, maxAge time.Duration) {
	http.SetCookie(w, &http.Cookie{ // #nosec G124 -- Secure follows the public URL scheme
		Name: name, Value: value, Path: "/", MaxAge: int(maxAge.Seconds()),
		Secure: s.d.Cfg.Secure(), HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
}

func (s *Service) clearCookie(w http.ResponseWriter, name string) {
	http.SetCookie(w, &http.Cookie{ // #nosec G124 -- Secure follows the public URL scheme
		Name: name, Value: "", Path: "/", MaxAge: -1,
		Secure: s.d.Cfg.Secure(), HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
}

// signIn starts a fresh session for u and sets the cookie. Any session the
// browser already had is ended first (no fixation, no stacking).
func (s *Service) signIn(ctx context.Context, w http.ResponseWriter, r *http.Request, u *User, method string) error {
	if c, err := r.Cookie(s.cookieSession); err == nil {
		_ = s.sessions.Delete(ctx, c.Value)
	}
	actor := Actor(r)
	var raw string
	err := s.d.DB.Tx(ctx, func(tx *sql.Tx) error {
		var err error
		if raw, err = s.sessions.CreateVia(ctx, tx, u.ID, actor.IP, r.UserAgent(), sessionMethod(method)); err != nil {
			return err
		}
		if err := s.store.touchLoginTx(ctx, tx, u.ID); err != nil {
			return err
		}
		actor.ActorUserID, actor.Action, actor.Target = u.ID, "auth.login", userTarget(u.ID)
		actor.Details = map[string]any{"method": method}
		return auditTx(ctx, tx, actor, s.store.now())
	})
	if err != nil {
		return err
	}
	s.setCookie(w, s.cookieSession, raw, SessionAbsolute)
	return nil
}

func (s *Service) page(w http.ResponseWriter, r *http.Request, status int, name string, p web.Page) {
	w.Header().Set("Cache-Control", "no-store")
	s.d.Render.Page(w, r, status, name, p)
}

func (s *Service) serverError(w http.ResponseWriter, r *http.Request, err error) {
	s.d.Log.ErrorContext(r.Context(), "accounts", "route", r.Pattern, "err", err)
	s.d.Errors.Error(w, r, http.StatusInternalServerError, "Something went wrong.")
}

func redirect(w http.ResponseWriter, r *http.Request, to string) {
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, web.SafeNext(to), http.StatusSeeOther) // #nosec G710 -- web.SafeNext keeps it a relative path
}

func humanWait(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "a minute"
	case d < time.Hour:
		return fmt.Sprintf("%d minutes", int(d.Minutes())+1)
	default:
		return "an hour"
	}
}
