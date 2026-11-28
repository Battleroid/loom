// Package admin serves the site admin panel under /admin (overview, users,
// invites, audit log, single sign-on; panel.go and audit.go) and
// every user's /settings (display name and password). Account rows belong
// to internal/accounts; this package writes the few columns it changes
// itself, through db.Tx, and audits with accounts.AuditTx.
package admin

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
	"github.com/Battleroid/loom/internal/avatars"
	"github.com/Battleroid/loom/internal/config"
	"github.com/Battleroid/loom/internal/db"
	"github.com/Battleroid/loom/internal/ids"
	"github.com/Battleroid/loom/internal/invites"
	"github.com/Battleroid/loom/internal/mail"
	"github.com/Battleroid/loom/internal/netguard"
	"github.com/Battleroid/loom/internal/ratelimit"
	"github.com/Battleroid/loom/internal/share"
	"github.com/Battleroid/loom/internal/web"
)

// MaxDisplayName is the longest display name, in characters.
const MaxDisplayName = 64

// Deps are the service's dependencies.
type Deps struct {
	DB            *db.DB
	Log           *slog.Logger
	Render        *web.Renderer
	Errors        *web.ErrorPages
	Accounts      *accounts.Service
	Kick          *share.Kicker // nil: no sidecar kicks
	PasswordLogin bool          // LOOM_PASSWORD_LOGIN
	OIDCName      string

	// The admin panel (panel.go).
	Invites    *invites.Service // nil: no invites section
	Mail       mail.Sender      // nil: mail.Disabled
	OIDC       config.OIDC      // as configured; the secret is never shown
	Origin     string           // LOOM_PUBLIC_URL
	OIDCClient *http.Client     // the SSO discovery test's client for a private issuer; nil: a plain one
	Guard      *netguard.Client // the discovery test's client for a public issuer; nil: netguard.New
	Resolver   netguard.Resolver
}

// Service is the admin and settings feature.
type Service struct {
	d        Deps
	pw       *ratelimit.Limiter // password changes per user
	mailTest *ratelimit.Limiter // test emails per admin
	ssoTest  *ratelimit.Limiter // discovery tests per admin
	now      func() time.Time
}

// New builds the service.
func New(d Deps) *Service {
	return &Service{d: d, pw: ratelimit.New(5, 15*time.Minute, 5), mailTest: ratelimit.New(3, time.Minute, 3), ssoTest: ratelimit.New(10, time.Minute, 10), now: time.Now}
}

// Register adds the routes.
func (s *Service) Register(r *web.Router) {
	r.HandleFunc("GET /admin", s.overviewPage, web.Admin())
	r.HandleFunc("GET /admin/invites", s.invitesPage, web.Admin())
	r.HandleFunc("GET /admin/audit", s.auditPage, web.Admin())
	r.HandleFunc("GET /admin/sso", s.ssoPage, web.Admin())
	r.HandleFunc("GET /api/admin/audit", s.listAudit, web.Admin())
	r.HandleFunc("POST /api/admin/mail/test", s.sendTestEmail, web.Admin())
	r.HandleFunc("POST /api/admin/sso/test", s.testDiscovery, web.Admin())
	r.HandleFunc("GET /admin/users", s.usersPage, web.Admin())
	r.HandleFunc("GET /api/admin/users", s.listUsers, web.Admin())
	r.HandleFunc("POST /api/admin/users", s.createUser, web.Admin())
	r.HandleFunc("PATCH /api/admin/users/{id}", s.updateUser, web.Admin())
	r.HandleFunc("POST /api/admin/users/{id}/mfa/reset", s.resetMFA, web.Admin())

	r.HandleFunc("GET /settings", s.settingsPage, web.SignedIn(), web.MFASetup())
	r.HandleFunc("PATCH /api/me", s.updateMe, web.SignedIn())
	r.HandleFunc("GET /password", s.passwordPage, web.SignedIn(), web.PasswordChange())
	r.HandleFunc("POST /api/me/password", s.changePassword, web.SignedIn(), web.PasswordChange())
}

func (s *Service) serverError(w http.ResponseWriter, r *http.Request, err error) {
	s.d.Log.ErrorContext(r.Context(), "admin", "route", r.Pattern, "err", err)
	s.d.Errors.Error(w, r, http.StatusInternalServerError, "Something went wrong.")
}

func (s *Service) fail(w http.ResponseWriter, r *http.Request, err error) {
	var ae *web.APIError
	switch {
	case errors.As(err, &ae):
		s.d.Errors.Error(w, r, ae.Status, ae.Msg)
	case errors.Is(err, accounts.ErrNotFound):
		s.d.Errors.Error(w, r, http.StatusNotFound, "No such user.")
	case errors.Is(err, accounts.ErrUsernameTaken):
		s.d.Errors.Error(w, r, http.StatusConflict, "That username is taken.")
	case errors.Is(err, accounts.ErrEmailTaken):
		s.d.Errors.Error(w, r, http.StatusConflict, "That email address is in use.")
	default:
		s.serverError(w, r, err)
	}
}

// --- users ------------------------------------------------------------------

// Identity is a linked SSO account, as the admin page shows it.
type Identity struct {
	Provider string `json:"provider"`
	Username string `json:"username"`
	Email    string `json:"email"`
}

// User is one account row for the admin page.
type User struct {
	ID          string     `json:"id"`
	Username    string     `json:"username"`
	Name        string     `json:"name"`
	Email       string     `json:"email"`
	Role        string     `json:"role"`
	Status      string     `json:"status"`
	HasPassword bool       `json:"hasPassword"`
	MustChange  bool       `json:"mustChangePassword"` // still the temporary password an admin set
	CreatedAt   time.Time  `json:"createdAt"`
	LastLoginAt *time.Time `json:"lastLoginAt"`
	Identities  []Identity `json:"identities"`
	Avatar      string     `json:"avatar"` // the picture's URL; "" for initials
	MFA         MFA        `json:"mfa"`
}

// MFA is a user's second factors as the admin page shows them.
type MFA struct {
	Enabled      bool `json:"enabled"` // a passkey or an authenticator app
	TOTP         bool `json:"totp"`
	Passkeys     int  `json:"passkeys"`
	RecoveryLeft int  `json:"recoveryLeft"`
}

func (s *Service) users(ctx context.Context, where string, args ...any) ([]User, error) {
	rows, err := s.d.DB.R.QueryContext(ctx, `SELECT id, username, coalesce(nullif(display_name, ''), username), coalesce(email, ''), role, status,
		password_hash IS NOT NULL, must_change_password, created_at, last_login_at FROM users `+where+` ORDER BY lower(username)`, args...) // #nosec G202 -- where is a constant from this file
	if err != nil {
		return nil, err
	}
	out := []User{}
	index := map[string]int{}
	for rows.Next() {
		var (
			u       User
			created int64
			last    sql.NullInt64
		)
		if err := rows.Scan(&u.ID, &u.Username, &u.Name, &u.Email, &u.Role, &u.Status, &u.HasPassword, &u.MustChange, &created, &last); err != nil {
			_ = rows.Close()
			return nil, err
		}
		u.CreatedAt, u.LastLoginAt, u.Identities = db.Time(created), db.NullTime(last), []Identity{}
		index[u.ID] = len(out)
		out = append(out, u)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	uids := make([]string, len(out))
	for i := range out {
		uids[i] = out[i].ID
	}
	pics := avatars.URLs(ctx, s.d.DB.R, uids)
	for i := range out {
		out[i].Avatar = pics[out[i].ID]
	}
	factors, err := s.d.Accounts.Store().AllFactors(ctx)
	if err != nil {
		return nil, err
	}
	for i := range out {
		f := factors[out[i].ID]
		out[i].MFA = MFA{Enabled: f.Any(), TOTP: f.TOTP, Passkeys: f.Passkeys, RecoveryLeft: f.RecoveryLeft}
	}
	irows, err := s.d.DB.R.QueryContext(ctx, `SELECT user_id, provider, coalesce(username, ''), coalesce(email, '') FROM user_identities ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = irows.Close() }()
	for irows.Next() {
		var uid string
		var id Identity
		if err := irows.Scan(&uid, &id.Provider, &id.Username, &id.Email); err != nil {
			return nil, err
		}
		if i, ok := index[uid]; ok {
			out[i].Identities = append(out[i].Identities, id)
		}
	}
	return out, irows.Err()
}

func (s *Service) user(ctx context.Context, id string) (*User, error) {
	us, err := s.users(ctx, `WHERE id = ?`, id)
	if err != nil {
		return nil, err
	}
	if len(us) == 0 {
		return nil, accounts.ErrNotFound
	}
	return &us[0], nil
}

// usersPage handles GET /admin/users.
func (s *Service) usersPage(w http.ResponseWriter, r *http.Request) {
	us, err := s.users(r.Context(), "")
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	me := auth.FromContext(r.Context()).UserID
	mine, err := s.d.Accounts.MFAStatus(r.Context(), me) // what the reset dialog asks the admin for
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.panel(w, r, SectionUsers, "Users", map[string]any{"Users": us, "Me": me, "PasswordLogin": s.d.PasswordLogin, "MyMFA": mine, "OIDCName": s.d.OIDCName})
}

// listUsers handles GET /api/admin/users.
func (s *Service) listUsers(w http.ResponseWriter, r *http.Request) {
	us, err := s.users(r.Context(), "")
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	web.JSON(w, http.StatusOK, map[string]any{"users": us})
}

// createUser handles POST /api/admin/users
// {"username","email","password","admin"}. The password is a temporary
// one the admin hands over: the user must change it at the first sign-in
// (must_change_password).
func (s *Service) createUser(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Username string `json:"username"`
		Email    string `json:"email"`
		Password string `json:"password"`
		Admin    bool   `json:"admin"`
	}
	if err := web.DecodeJSON(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	nu := accounts.NewUser{Username: strings.TrimSpace(in.Username), Role: auth.RoleUser}
	if in.Admin {
		nu.Role = auth.RoleAdmin
	}
	if err := accounts.ValidUsername(nu.Username); err != nil {
		s.d.Errors.Error(w, r, http.StatusUnprocessableEntity, "Usernames are 1–32 letters, digits, dots, dashes or underscores, starting with a letter or digit.")
		return
	}
	if e := strings.TrimSpace(in.Email); e != "" {
		email, err := accounts.NormalizeEmail(e)
		if err != nil {
			s.d.Errors.Error(w, r, http.StatusUnprocessableEntity, "That email address doesn't look right.")
			return
		}
		nu.Email = email
	}
	if in.Password != "" || s.d.PasswordLogin {
		if err := auth.CheckPassword(in.Password); err != nil {
			s.d.Errors.Error(w, r, http.StatusUnprocessableEntity, fmt.Sprintf("Use a password of at least %d characters.", auth.MinPasswordLen))
			return
		}
		hash, err := auth.HashPassword(ctx, in.Password)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		nu.PasswordHash, nu.MustChangePassword = hash, true
	}
	u, err := s.d.Accounts.Store().CreateUser(ctx, nu, accounts.Actor(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out, err := s.user(ctx, u.ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	web.JSON(w, http.StatusCreated, map[string]any{"user": out})
}

// lastActiveAdmin reports whether uid is the only active admin.
func lastActiveAdmin(ctx context.Context, tx *sql.Tx, uid string) (bool, error) {
	var others int
	err := tx.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE role = 'admin' AND status = 'active' AND id != ?`, uid).Scan(&others)
	return others == 0, err
}

var errLastAdmin = web.Errorf(http.StatusConflict, "That is the last active admin. Promote someone else first.")

// updateUser handles PATCH /api/admin/users/{id}
// {"role"?:"user|admin","status"?:"active|disabled"}. Disabling ends the
// user's sessions and closes their sockets; a role change makes their
// sockets reconnect with the new role. Admins can't change themselves
// here, and the last active admin can't be demoted or disabled.
func (s *Service) updateUser(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	me := auth.FromContext(ctx)
	uid := r.PathValue("id")
	if !ids.Valid(uid) {
		s.fail(w, r, accounts.ErrNotFound)
		return
	}
	var in struct {
		Role   *string `json:"role"`
		Status *string `json:"status"`
	}
	if err := web.DecodeJSON(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	if in.Role == nil && in.Status == nil {
		s.d.Errors.Error(w, r, http.StatusUnprocessableEntity, "Send a role or a status.")
		return
	}
	if in.Role != nil && *in.Role != string(auth.RoleUser) && *in.Role != string(auth.RoleAdmin) {
		s.d.Errors.Error(w, r, http.StatusUnprocessableEntity, "Role must be user or admin.")
		return
	}
	if in.Status != nil && *in.Status != accounts.StatusActive && *in.Status != accounts.StatusDisabled {
		s.d.Errors.Error(w, r, http.StatusUnprocessableEntity, "Status must be active or disabled.")
		return
	}
	if uid == me.UserID {
		s.d.Errors.Error(w, r, http.StatusConflict, "You can't change your own role or status here.")
		return
	}
	var before share.Roles
	if in.Role != nil {
		before = s.d.Kick.UserEverywhere(ctx, uid)
	}
	disabled := false
	err := s.d.DB.Tx(ctx, func(tx *sql.Tx) error {
		var role, status string
		if err := tx.QueryRowContext(ctx, `SELECT role, status FROM users WHERE id = ?`, uid).Scan(&role, &status); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return accounts.ErrNotFound
			}
			return err
		}
		losesAdmin := role == string(auth.RoleAdmin) && status == accounts.StatusActive &&
			((in.Role != nil && *in.Role != role) || (in.Status != nil && *in.Status == accounts.StatusDisabled))
		if losesAdmin {
			last, err := lastActiveAdmin(ctx, tx, uid)
			if err != nil {
				return err
			}
			if last {
				return errLastAdmin
			}
		}
		now := db.Millis(s.now())
		actor := accounts.Actor(r)
		if in.Role != nil && *in.Role != role {
			if _, err := tx.ExecContext(ctx, `UPDATE users SET role = ?, updated_at = ? WHERE id = ?`, *in.Role, now, uid); err != nil {
				return err
			}
			a := actor
			a.Action, a.Target, a.Details = "user.role_change", "user:"+uid, map[string]any{"from": role, "to": *in.Role}
			if err := accounts.AuditTx(ctx, tx, a); err != nil {
				return err
			}
		}
		if in.Status != nil && *in.Status != status {
			if _, err := tx.ExecContext(ctx, `UPDATE users SET status = ?, updated_at = ? WHERE id = ?`, *in.Status, now, uid); err != nil {
				return err
			}
			action := "user.enable"
			if *in.Status == accounts.StatusDisabled {
				action, disabled = "user.disable", true
				if err := s.d.Accounts.Sessions().RevokeAllTx(ctx, tx, uid); err != nil {
					return err
				}
			}
			a := actor
			a.Action, a.Target = action, "user:"+uid
			if err := accounts.AuditTx(ctx, tx, a); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	switch {
	case disabled:
		s.d.Kick.User(ctx, uid)
	case before != nil:
		s.d.Kick.Changed(ctx, before)
	}
	u, err := s.user(ctx, uid)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	web.JSON(w, http.StatusOK, map[string]any{"user": u})
}

// --- settings ---------------------------------------------------------------

// settingsPage handles GET /settings.
func (s *Service) settingsPage(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	u, err := s.user(r.Context(), p.UserID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	var display sql.NullString
	if err := s.d.DB.R.QueryRowContext(r.Context(), `SELECT display_name FROM users WHERE id = ?`, p.UserID).Scan(&display); err != nil {
		s.serverError(w, r, err)
		return
	}
	mfa, err := s.d.Accounts.MFAStatus(r.Context(), p.UserID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	scripts := []string{"js/settings.js"}
	if mfa.Available {
		scripts = append(scripts, "js/mfa.js")
	}
	sso := s.ssoView(r, p, u)
	s.d.Render.Page(w, r, http.StatusOK, "settings/settings", web.Page{
		Title: "Settings", Scripts: scripts, Styles: []string{"css/perms.css", "css/mfa.css"},
		Data: map[string]any{"User": u, "DisplayName": display.String, "PasswordLogin": s.d.PasswordLogin, "OIDCName": s.d.OIDCName,
			"MFA": mfa, "MustEnrollMFA": p.MustEnrollMFA, "SSO": sso},
	})
}

// SSOView is the single sign-on row of the settings Sign-in section.
type SSOView struct {
	Enabled       bool      // LOOM_OIDC_* is configured
	Name          string    // LOOM_OIDC_NAME
	Linked        *Identity // the identity from the configured provider (or any, when SSO is off)
	CanUnlink     bool      // the account still signs in another way without it
	PasswordProof bool      // confirm-it's-you asks for the password
	Admin         bool      // a site admin: point at /admin/sso when SSO is off
	State         string    // "linked", "unlinked" or "off" (data-sso-state)
	Notice        string    // ?sso=linked|unlinked after a change
}

func (s *Service) ssoView(r *http.Request, p *auth.Principal, u *User) SSOView {
	v := SSOView{Enabled: s.d.Accounts.OIDCEnabled(), Name: s.d.OIDCName, Admin: p.IsAdmin(), State: "off"}
	if v.Name == "" {
		v.Name = "single sign-on"
	}
	if len(u.Identities) > 0 {
		id := u.Identities[0]
		v.Linked = &id
	}
	pwCounts := u.HasPassword && s.d.PasswordLogin
	v.PasswordProof = pwCounts
	v.CanUnlink = v.Linked != nil && (pwCounts || len(u.Identities) > 1)
	switch {
	case v.Linked != nil:
		v.State = "linked"
	case v.Enabled:
		v.State = "unlinked"
	}
	if n := r.URL.Query().Get("sso"); n == "linked" || n == "unlinked" {
		v.Notice = n
	}
	return v
}

// updateMe handles PATCH /api/me {"displayName"}: "" goes back to the
// username.
func (s *Service) updateMe(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p := auth.FromContext(ctx)
	var in struct {
		DisplayName string `json:"displayName"`
	}
	if err := web.DecodeJSON(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	name := strings.Join(strings.Fields(in.DisplayName), " ")
	if utf8.RuneCountInString(name) > MaxDisplayName {
		s.d.Errors.Error(w, r, http.StatusUnprocessableEntity, fmt.Sprintf("Display names are at most %d characters.", MaxDisplayName))
		return
	}
	var v any
	if name != "" {
		v = name
	}
	err := s.d.DB.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET display_name = ?, updated_at = ? WHERE id = ?`, v, db.Millis(s.now()), p.UserID); err != nil {
			return err
		}
		a := accounts.Actor(r)
		a.Action, a.Target, a.Details = "user.profile", "user:"+p.UserID, map[string]any{"displayName": name}
		return accounts.AuditTx(ctx, tx, a)
	})
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if name == "" {
		name = p.Username
	}
	web.JSON(w, http.StatusOK, map[string]any{"name": name})
}

// changePassword handles POST /api/me/password {"current","new"}. It ends
// every session of the user, this one included, and gives this browser a
// fresh session cookie. Accounts without a password (SSO only)
// can't set one here.
func (s *Service) changePassword(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p := auth.FromContext(ctx)
	if !s.d.PasswordLogin {
		s.d.Errors.Error(w, r, http.StatusForbidden, "Password sign-in is off on this server.")
		return
	}
	if ok, wait := s.pw.Allow("pw:" + p.UserID); !ok {
		w.Header().Set("Retry-After", fmt.Sprint(int(wait.Seconds())+1))
		s.d.Errors.Error(w, r, http.StatusTooManyRequests, "Too many attempts. Try again later.")
		return
	}
	var in struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if err := web.DecodeJSON(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	u, err := s.d.Accounts.Store().User(ctx, p.UserID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !u.HasPassword() {
		s.d.Errors.Error(w, r, http.StatusConflict, "This account signs in with SSO and has no password.")
		return
	}
	ok, _, err := auth.VerifyPassword(ctx, u.PasswordHash, in.Current)
	if err != nil && !errors.Is(err, auth.ErrMalformedHash) {
		s.serverError(w, r, err)
		return
	}
	if !ok {
		s.d.Errors.Error(w, r, http.StatusUnprocessableEntity, "Your current password is wrong.")
		return
	}
	if err := auth.CheckPassword(in.New); err != nil {
		s.d.Errors.Error(w, r, http.StatusUnprocessableEntity, fmt.Sprintf("Use a password of at least %d characters.", auth.MinPasswordLen))
		return
	}
	if in.New == in.Current {
		s.d.Errors.Error(w, r, http.StatusUnprocessableEntity, "Choose a new password, not the current one.")
		return
	}
	hash, err := auth.HashPassword(ctx, in.New)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	// Every session ends, this one too: the browser that made the change
	// gets a fresh one, so a copy of its old cookie is worth nothing.
	actor := accounts.Actor(r)
	var fresh string
	method := s.d.Accounts.Sessions().MethodOf(ctx, p.SessionID) // the new session signed in the same way
	err = s.d.DB.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET password_hash = ?, must_change_password = 0, updated_at = ? WHERE id = ?`, hash, db.Millis(s.now()), p.UserID); err != nil {
			return err
		}
		if err := s.d.Accounts.Sessions().RevokeAllTx(ctx, tx, p.UserID); err != nil {
			return err
		}
		var err error
		if fresh, err = s.d.Accounts.Sessions().CreateVia(ctx, tx, p.UserID, actor.IP, r.UserAgent(), method); err != nil {
			return err
		}
		a := actor
		a.Action, a.Target = "user.password_change", "user:"+p.UserID
		return accounts.AuditTx(ctx, tx, a)
	})
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.pw.Reset("pw:" + p.UserID)
	s.d.Accounts.SetSessionCookie(w, fresh)
	// The signed-out sessions may have boards open: close their sockets.
	// (This session's own board tabs close too, and reopen on reload.)
	s.d.Kick.User(ctx, p.UserID)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

// passwordPage handles GET /password: where a session with a temporary
// password is sent until it picks its own. Anyone else goes to settings.
func (s *Service) passwordPage(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	next := web.SafeNext(r.URL.Query().Get("next"))
	w.Header().Set("Cache-Control", "no-store")
	if !p.MustChangePassword {
		http.Redirect(w, r, "/settings#settings-password", http.StatusSeeOther)
		return
	}
	s.d.Render.Page(w, r, http.StatusOK, "auth/password", web.Page{
		Title: "Choose a password", Scripts: []string{"js/password.js"}, NoReferrer: true,
		Data: map[string]any{"Username": p.Username, "Next": next},
	})
}

// resetMFA handles POST /api/admin/users/{id}/mfa/reset with the admin's
// own proof ({"current","code"|"passkey"}, as in accounts.Proof): every
// second factor of the user goes, their sessions end and their sockets
// close (accounts.AdminResetMFA). They sign in with the password alone
// next time and can set a factor up again.
func (s *Service) resetMFA(w http.ResponseWriter, r *http.Request) {
	uid := r.PathValue("id")
	if !ids.Valid(uid) {
		s.fail(w, r, accounts.ErrNotFound)
		return
	}
	var pr accounts.Proof
	if err := web.DecodeJSON(r, &pr); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.d.Accounts.AdminResetMFA(r, uid, pr); err != nil {
		s.fail(w, r, err)
		return
	}
	u, err := s.user(r.Context(), uid)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	web.JSON(w, http.StatusOK, map[string]any{"user": u})
}
