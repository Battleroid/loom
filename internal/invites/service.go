package invites

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/clientip"
	"github.com/Battleroid/loom/internal/db"
	"github.com/Battleroid/loom/internal/ids"
	"github.com/Battleroid/loom/internal/mail"
	"github.com/Battleroid/loom/internal/ratelimit"
	"github.com/Battleroid/loom/internal/web"
)

// Limits on what an admin may ask for.
const (
	MaxExpiry      = 90 * 24 * time.Hour
	DefaultExpiry  = 7 * 24 * time.Hour // email invites, when none is given
	maxDisplayName = 64                 // as internal/admin.MaxDisplayName
)

// Deps are the service's dependencies.
type Deps struct {
	DB            *db.DB
	Log           *slog.Logger
	Render        *web.Renderer
	Errors        *web.ErrorPages
	Accounts      *accounts.Service
	Mail          mail.Sender // nil: mail.Disabled
	Origin        string      // LOOM_PUBLIC_URL without a trailing slash
	SiteName      string      // "loom"
	PasswordLogin bool
	OIDCName      string // "" when SSO is not configured
}

// Service is the invites feature.
type Service struct {
	d     Deps
	store *Store
	lim   *ratelimit.Limiter // redeem requests per client address
}

// New builds the service and wires its store into accounts (the SSO path).
func New(d Deps) *Service {
	if d.Mail == nil {
		d.Mail = mail.Disabled{}
	}
	s := &Service{d: d, store: NewStore(d.DB), lim: ratelimit.New(20, time.Minute, 20)}
	if d.Accounts != nil {
		d.Accounts.SetInvites(s.store)
	}
	return s
}

// Store returns the invite store (the admin pages read it).
func (s *Service) Store() *Store { return s.store }

// MailEnabled reports whether email invites are offered.
func (s *Service) MailEnabled() bool { return s.d.Mail.Enabled() }

// Register adds the routes.
func (s *Service) Register(r *web.Router) {
	r.HandleFunc("GET /api/admin/invites", s.list, web.Admin())
	r.HandleFunc("POST /api/admin/invites", s.create, web.Admin())
	r.HandleFunc("DELETE /api/admin/invites/{id}", s.revoke, web.Admin())

	r.HandleFunc("GET /invite/{token}", s.page, web.Public(), web.Redact())
	r.HandleFunc("POST /invite/{token}", s.redeem, web.Public(), web.Redact())
	r.HandleFunc("GET /invite/{token}/sso", s.sso, web.Public(), web.Redact())
}

// URL is an invite's link.
func (s *Service) URL(token string) string { return s.d.Origin + "/invite/" + token }

func (s *Service) serverError(w http.ResponseWriter, r *http.Request, err error) {
	s.d.Log.ErrorContext(r.Context(), "invites", "route", r.Pattern, "err", err)
	s.d.Errors.Error(w, r, http.StatusInternalServerError, "Something went wrong.")
}

// --- admin API --------------------------------------------------------------

// list handles GET /api/admin/invites.
func (s *Service) list(w http.ResponseWriter, r *http.Request) {
	in, err := s.store.List(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	web.JSON(w, http.StatusOK, map[string]any{"invites": in, "mail": s.MailEnabled()})
}

// create handles POST /api/admin/invites
// {"kind":"link|email","email"?,"role"?:"user|admin","expiresIn"?:seconds,"next"?}.
// A link answers 201 {"invite","url"} (the URL is shown once); an email
// invite is sent first and answers 201 {"invite"}.
func (s *Service) create(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Kind      string `json:"kind"`
		Email     string `json:"email"`
		Role      string `json:"role"`
		ExpiresIn int64  `json:"expiresIn"`
		Next      string `json:"next"`
	}
	if err := web.DecodeJSON(r, &in); err != nil {
		var ae *web.APIError
		if errors.As(err, &ae) {
			s.d.Errors.Error(w, r, ae.Status, ae.Msg)
			return
		}
		s.serverError(w, r, err)
		return
	}
	ni := NewInvite{Kind: in.Kind, Role: auth.Role(in.Role)}
	if ni.Kind == "" {
		ni.Kind = KindLink
	}
	if ni.Role == "" {
		ni.Role = auth.RoleUser
	}
	switch {
	case ni.Kind != KindLink && ni.Kind != KindEmail:
		s.d.Errors.Error(w, r, http.StatusUnprocessableEntity, "Kind must be link or email.")
		return
	case ni.Role != auth.RoleUser && ni.Role != auth.RoleAdmin:
		s.d.Errors.Error(w, r, http.StatusUnprocessableEntity, "Role must be user or admin.")
		return
	case in.ExpiresIn < 0 || time.Duration(in.ExpiresIn)*time.Second > MaxExpiry:
		s.d.Errors.Error(w, r, http.StatusUnprocessableEntity, "Invites expire within 90 days, or never.")
		return
	case ni.Kind == KindEmail && !s.MailEnabled():
		s.d.Errors.Error(w, r, http.StatusConflict, "Email is not set up on this server. Make a link instead.")
		return
	}
	ni.Expires = time.Duration(in.ExpiresIn) * time.Second
	if e := strings.TrimSpace(in.Email); e != "" {
		email, err := accounts.NormalizeEmail(e)
		if err != nil {
			s.d.Errors.Error(w, r, http.StatusUnprocessableEntity, "That email address doesn't look right.")
			return
		}
		ni.Email = email
	}
	if ni.Kind == KindEmail {
		if ni.Email == "" {
			s.d.Errors.Error(w, r, http.StatusUnprocessableEntity, "Give the address to send the invite to.")
			return
		}
		if ni.Expires == 0 {
			ni.Expires = DefaultExpiry
		}
	}
	if n := strings.TrimSpace(in.Next); n != "" {
		ni.Next = web.SafeNext(n)
	}
	ctx := r.Context()
	if ni.Email != "" {
		if _, err := s.d.Accounts.Store().UserByEmail(ctx, ni.Email); err == nil {
			s.d.Errors.Error(w, r, http.StatusConflict, "An account here already uses that email address.")
			return
		} else if !errors.Is(err, accounts.ErrNotFound) {
			s.serverError(w, r, err)
			return
		}
	}
	actor := accounts.Actor(r)
	inv, token, err := s.store.Create(ctx, ni, actor)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if ni.Kind == KindLink {
		web.JSON(w, http.StatusCreated, map[string]any{"invite": inv, "url": s.URL(token)})
		return
	}
	// Sent now, not queued: a refusal is reported here and no invite is kept.
	if err := mail.SendNow(ctx, s.d.Mail, s.message(r, inv, token)); err != nil {
		s.d.Log.WarnContext(ctx, "invite email not sent", "invite", inv.ID, "err", err)
		_ = s.store.Delete(context.WithoutCancel(ctx), inv.ID)
		s.d.Errors.Error(w, r, http.StatusBadGateway, "The invite email could not be sent. Check the mail settings, or make a link instead.")
		return
	}
	if err := s.store.MarkSent(ctx, inv.ID, actor); err != nil {
		s.serverError(w, r, err)
		return
	}
	if inv, err = s.store.Get(ctx, inv.ID); err != nil {
		s.serverError(w, r, err)
		return
	}
	web.JSON(w, http.StatusCreated, map[string]any{"invite": inv})
}

// message is the invite email.
func (s *Service) message(r *http.Request, inv *Invite, token string) mail.Message {
	site := s.d.SiteName
	if site == "" {
		site = "loom"
	}
	d := mail.InviteData{Site: site, To: inv.Email, By: "An admin", URL: s.URL(token)}
	replyTo := ""
	if p := auth.FromContext(r.Context()); p != nil {
		d.By = p.Username
		if u, err := s.d.Accounts.Store().User(r.Context(), p.UserID); err == nil {
			replyTo = u.Email
			var name string
			if s.d.DB.R.QueryRowContext(r.Context(), `SELECT coalesce(display_name, '') FROM users WHERE id = ?`, u.ID).Scan(&name) == nil && name != "" {
				d.By = name
			}
		}
	}
	if inv.ExpiresAt != nil {
		d.Expires = humanDuration(inv.ExpiresAt.Sub(inv.CreatedAt))
	}
	m := mail.InviteEmail(d)
	m.ReplyTo = replyTo
	return m
}

// humanDuration is an invite's lifetime in its largest whole unit ("7 days").
func humanDuration(d time.Duration) string {
	for _, u := range []struct {
		d    time.Duration
		name string
	}{{24 * time.Hour, "day"}, {time.Hour, "hour"}, {time.Minute, "minute"}} {
		if n := int64(d / u.d); n >= 1 {
			if n == 1 {
				return "1 " + u.name
			}
			return fmt.Sprintf("%d %ss", n, u.name)
		}
	}
	return "a minute"
}

// revoke handles DELETE /api/admin/invites/{id}.
func (s *Service) revoke(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !ids.Valid(id) {
		s.d.Errors.Error(w, r, http.StatusNotFound, "No such invite.")
		return
	}
	switch err := s.store.Revoke(r.Context(), id, accounts.Actor(r)); {
	case errors.Is(err, ErrNotFound):
		s.d.Errors.Error(w, r, http.StatusNotFound, "No such invite.")
	case errors.Is(err, ErrNotPending):
		s.d.Errors.Error(w, r, http.StatusConflict, "That invite was already used or revoked.")
	case err != nil:
		s.serverError(w, r, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// --- redeeming --------------------------------------------------------------

const msgGone = "This invite is no longer valid. Ask an admin for a new one."

func (s *Service) allow(w http.ResponseWriter, r *http.Request) bool {
	ok, wait := s.lim.Allow(clientip.LimitKey(clientip.From(r.Context())))
	if !ok {
		w.Header().Set("Retry-After", fmt.Sprint(int(wait.Seconds())+1))
		s.d.Errors.Error(w, r, http.StatusTooManyRequests, "Too many attempts. Try again in a minute.")
	}
	return ok
}

// form is the redeem page's data.
type form struct {
	Token, Username, DisplayName, Email, Error string
	EmailFixed                                 bool // an email invite: the address is the one it was sent to
	Role                                       string
	PasswordLogin                              bool
	OIDCName                                   string
	SignedInAs                                 string
}

func (s *Service) render(w http.ResponseWriter, r *http.Request, status int, inv *Invite, f form) {
	f.EmailFixed = inv.Kind == KindEmail && inv.Email != ""
	if f.EmailFixed || f.Email == "" {
		f.Email = inv.Email
	}
	f.Role, f.PasswordLogin, f.OIDCName = inv.Role, s.d.PasswordLogin, s.d.OIDCName
	if p := auth.FromContext(r.Context()); p != nil {
		f.SignedInAs = p.Username
	}
	s.d.Render.Page(w, r, status, "auth/invite", web.Page{Title: "You're invited", NoReferrer: true, Styles: []string{"css/admin.css"}, Data: f})
}

func (s *Service) gone(w http.ResponseWriter, r *http.Request) {
	s.d.Errors.Error(w, r, http.StatusGone, msgGone)
}

// lookup finds the pending invite behind the path's token, or answers.
func (s *Service) lookup(w http.ResponseWriter, r *http.Request) (*Invite, string, bool) {
	if !s.allow(w, r) {
		return nil, "", false
	}
	token := r.PathValue("token")
	inv, err := s.store.Lookup(r.Context(), token)
	switch {
	case errors.Is(err, accounts.ErrInviteInvalid):
		s.gone(w, r)
		return nil, "", false
	case err != nil:
		s.serverError(w, r, err)
		return nil, "", false
	}
	return inv, token, true
}

// page handles GET /invite/{token}.
func (s *Service) page(w http.ResponseWriter, r *http.Request) {
	inv, token, ok := s.lookup(w, r)
	if !ok {
		return
	}
	s.render(w, r, http.StatusOK, inv, form{Token: token})
}

// redeem handles POST /invite/{token} (form username, displayName, email,
// password): the account is made, the invite used and the browser signed
// in, in that order; a refused form leaves the invite unused.
func (s *Service) redeem(w http.ResponseWriter, r *http.Request) {
	inv, token, ok := s.lookup(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	f := form{
		Token:       token,
		Username:    strings.TrimSpace(r.PostFormValue("username")),
		DisplayName: strings.Join(strings.Fields(r.PostFormValue("displayName")), " "),
		Email:       strings.TrimSpace(r.PostFormValue("email")),
	}
	fail := func(status int, msg string) {
		f.Error = msg
		s.render(w, r, status, inv, f)
	}
	if !s.d.PasswordLogin {
		fail(http.StatusForbidden, "Password sign-in is off on this server. Continue with "+s.d.OIDCName+" instead.")
		return
	}
	password := r.PostFormValue("password")
	if err := accounts.ValidUsername(f.Username); err != nil {
		fail(http.StatusUnprocessableEntity, "Usernames are 1–32 letters, digits, dots, dashes or underscores, starting with a letter or digit.")
		return
	}
	if utf8.RuneCountInString(f.DisplayName) > maxDisplayName {
		fail(http.StatusUnprocessableEntity, fmt.Sprintf("Display names are at most %d characters.", maxDisplayName))
		return
	}
	email, verified := "", false
	if inv.Kind == KindEmail && inv.Email != "" {
		email, verified = inv.Email, true // it reached this address
	} else if f.Email != "" {
		e, err := accounts.NormalizeEmail(f.Email)
		if err != nil {
			fail(http.StatusUnprocessableEntity, "That email address doesn't look right.")
			return
		}
		email = e
	}
	if err := auth.CheckPassword(password); err != nil {
		fail(http.StatusUnprocessableEntity, fmt.Sprintf("Use a password of at least %d characters.", auth.MinPasswordLen))
		return
	}
	hash, err := auth.HashPassword(ctx, password)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	var uid, next string
	err = s.d.DB.Tx(ctx, func(tx *sql.Tx) error {
		claim, err := s.store.ClaimTx(ctx, tx, token, s.store.now())
		if err != nil {
			return err
		}
		next = claim.Next
		nu := accounts.NewUser{Username: f.Username, Email: email, EmailVerified: verified, PasswordHash: hash, Role: claim.Role}
		if uid, err = s.d.Accounts.Store().CreateUserTx(ctx, tx, nu); err != nil {
			return err
		}
		if f.DisplayName != "" {
			if _, err := tx.ExecContext(ctx, `UPDATE users SET display_name = ? WHERE id = ?`, f.DisplayName, uid); err != nil {
				return err
			}
		}
		if err := s.store.UsedByTx(ctx, tx, claim.ID, uid); err != nil {
			return err
		}
		a := accounts.Actor(r)
		a.ActorUserID, a.Action, a.Target = uid, "user.register", "user:"+uid
		a.Details = map[string]any{"via": "invite", "invite": claim.ID, "role": claim.Role, "username": f.Username}
		if err := accounts.AuditTx(ctx, tx, a); err != nil {
			return err
		}
		a.Action, a.Target, a.Details = "invite.redeem", "invite:"+claim.ID, map[string]any{"user": uid, "method": "password"}
		return accounts.AuditTx(ctx, tx, a)
	})
	switch {
	case errors.Is(err, accounts.ErrInviteInvalid):
		s.gone(w, r)
		return
	case errors.Is(err, accounts.ErrUsernameTaken):
		fail(http.StatusConflict, "That username is taken. Choose another.")
		return
	case errors.Is(err, accounts.ErrEmailTaken):
		fail(http.StatusConflict, "That email address is in use by another account.")
		return
	case err != nil:
		s.serverError(w, r, err)
		return
	}
	if err := s.d.Accounts.SignIn(w, r, uid, "invite"); err != nil {
		s.serverError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, web.SafeNext(next), http.StatusSeeOther) // #nosec G710 -- web.SafeNext keeps it a relative path
}

// sso handles GET /invite/{token}/sso: "Continue with <SSO>" starts the
// OIDC flow with the invite in its state (accounts.StartInviteSSO).
func (s *Service) sso(w http.ResponseWriter, r *http.Request) {
	if !s.d.Accounts.OIDCEnabled() {
		s.d.Errors.NotFound(w, r)
		return
	}
	_, token, ok := s.lookup(w, r)
	if !ok {
		return
	}
	w.Header().Set("Referrer-Policy", "no-referrer") // the URL carries the token
	s.d.Accounts.StartInviteSSO(w, r, token)
}
