package accounts

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/db"
	"github.com/Battleroid/loom/internal/ids"
)

// Store errors callers branch on.
var (
	ErrNotFound      = errors.New("not found")
	ErrUsernameTaken = errors.New("username is taken")
	ErrEmailTaken    = errors.New("email address is in use")
	ErrBadUsername   = errors.New("username must be 1-32 letters, digits, '.', '_' or '-', starting with a letter or digit")
	ErrBadEmail      = errors.New("email address is not valid")
	ErrHasUsers      = errors.New("an account already exists")
)

// User statuses.
const (
	StatusActive   = "active"
	StatusDisabled = "disabled"
)

// User is an account.
type User struct {
	ID              string
	Username        string
	Email           string // "" when the account has none
	EmailVerifiedAt *time.Time
	PasswordHash    string // "" for SSO-only accounts
	Role            auth.Role
	Status          string
	CreatedAt       time.Time
	LastLoginAt     *time.Time
}

// HasPassword reports whether the account can sign in with a password.
func (u *User) HasPassword() bool { return u.PasswordHash != "" }

// Active reports whether the account may sign in.
func (u *User) Active() bool { return u.Status == StatusActive }

// Store reads and writes accounts. Every write is one db.Tx.
type Store struct {
	db  *db.DB
	now func() time.Time
}

// NewStore returns a store on d.
func NewStore(d *db.DB) *Store { return &Store{db: d, now: time.Now} }

const userCols = `id, username, email, email_verified_at, password_hash, role, status, created_at, last_login_at`

type scanner interface{ Scan(dest ...any) error }

type queryer interface {
	QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row
}

func scanUser(row scanner) (*User, error) {
	var (
		u              User
		email, hash    sql.NullString
		verified, last sql.NullInt64
		created        int64
		role           string
	)
	if err := row.Scan(&u.ID, &u.Username, &email, &verified, &hash, &role, &u.Status, &created, &last); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	u.Email, u.PasswordHash, u.Role = email.String, hash.String, auth.Role(role)
	u.EmailVerifiedAt, u.LastLoginAt, u.CreatedAt = db.NullTime(verified), db.NullTime(last), db.Time(created)
	return &u, nil
}

func (s *Store) userWhere(ctx context.Context, where string, args ...any) (*User, error) {
	return scanUser(s.db.R.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE `+where, args...)) // #nosec G202 -- where is a constant from this package
}

// User returns the user with id.
func (s *Store) User(ctx context.Context, id string) (*User, error) {
	return s.userWhere(ctx, `id = ?`, id)
}

// UserByUsername finds a user by name (case-insensitive).
func (s *Store) UserByUsername(ctx context.Context, name string) (*User, error) {
	return s.userWhere(ctx, `username = ?`, name)
}

// UserByEmail finds a user by email (case-insensitive).
func (s *Store) UserByEmail(ctx context.Context, email string) (*User, error) {
	if email == "" {
		return nil, ErrNotFound
	}
	return s.userWhere(ctx, `email = ?`, email)
}

// UserByLogin finds a user by username, or by email when login contains '@'.
func (s *Store) UserByLogin(ctx context.Context, login string) (*User, error) {
	if strings.Contains(login, "@") {
		return s.UserByEmail(ctx, login)
	}
	return s.UserByUsername(ctx, login)
}

// CountUsers returns the number of accounts.
func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.db.R.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&n)
	return n, err
}

var usernameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,31}$`)

// ValidUsername checks the username rules.
func ValidUsername(name string) error {
	if !usernameRE.MatchString(name) {
		return ErrBadUsername
	}
	return nil
}

// NormalizeEmail trims and checks an address (the common local@domain shape).
func NormalizeEmail(email string) (string, error) {
	email = strings.TrimSpace(email)
	local, domain, ok := strings.Cut(email, "@")
	if !ok || local == "" || domain == "" || len(email) > 254 || strings.ContainsAny(email, " \t\r\n<>,;\"") ||
		strings.Contains(domain, "@") || !strings.Contains(domain, ".") || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") {
		return "", ErrBadEmail
	}
	return email, nil
}

// NewUser describes an account to create.
type NewUser struct {
	Username      string
	Email         string // optional
	EmailVerified bool
	PasswordHash  string // optional (SSO only)
	Role          auth.Role
	// MustChangePassword makes the first sign-in change the password (a
	// temporary one an admin handed over). Ignored without a password.
	MustChangePassword bool
}

func mapConstraint(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "UNIQUE constraint failed: users.username"):
		return ErrUsernameTaken
	case strings.Contains(msg, "UNIQUE constraint failed: users.email"):
		return ErrEmailTaken
	}
	return err
}

func createUserTx(ctx context.Context, tx *sql.Tx, nu NewUser, now time.Time) (string, error) {
	if err := ValidUsername(nu.Username); err != nil {
		return "", err
	}
	if nu.Role == "" {
		nu.Role = auth.RoleUser
	}
	if nu.Role != auth.RoleUser && nu.Role != auth.RoleAdmin {
		return "", fmt.Errorf("unknown role %q", nu.Role)
	}
	var email, hash, verified any
	if nu.Email != "" {
		email = nu.Email
		if nu.EmailVerified {
			verified = db.Millis(now)
		}
	}
	if nu.PasswordHash != "" {
		hash = nu.PasswordHash
	}
	must := 0
	if nu.MustChangePassword && nu.PasswordHash != "" {
		must = 1
	}
	id := ids.New()
	_, err := tx.ExecContext(ctx, `INSERT INTO users (id, username, email, email_verified_at, password_hash, role, must_change_password, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, id, nu.Username, email, verified, hash, string(nu.Role), must, db.Millis(now), db.Millis(now))
	if err != nil {
		return "", mapConstraint(err)
	}
	return id, nil
}

// CreateUser creates an account.
func (s *Store) CreateUser(ctx context.Context, nu NewUser, actor AuditEntry) (*User, error) {
	var id string
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		var err error
		if id, err = createUserTx(ctx, tx, nu, s.now()); err != nil {
			return err
		}
		actor.Action, actor.Target = "user.create", userTarget(id)
		actor.Details = mergeDetails(actor.Details, map[string]any{"username": nu.Username, "role": nu.Role})
		return auditTx(ctx, tx, actor, s.now())
	})
	if err != nil {
		return nil, err
	}
	return s.User(ctx, id)
}

// CreateFirstAdmin creates an admin account only while no account exists:
// the check and the insert are one write transaction, so two setup
// submissions can't both succeed. It returns ErrHasUsers otherwise.
func (s *Store) CreateFirstAdmin(ctx context.Context, nu NewUser, actor AuditEntry) (*User, error) {
	nu.Role = auth.RoleAdmin
	var id string
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM users)`).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return ErrHasUsers
		}
		var err error
		if id, err = createUserTx(ctx, tx, nu, s.now()); err != nil {
			return err
		}
		actor.Action, actor.Target = "user.create", userTarget(id)
		actor.Details = mergeDetails(actor.Details, map[string]any{"username": nu.Username, "role": nu.Role, "via": "setup"})
		return auditTx(ctx, tx, actor, s.now())
	})
	if err != nil {
		return nil, err
	}
	return s.User(ctx, id)
}

// Rehash replaces a password hash made with old parameters.
func (s *Store) Rehash(ctx context.Context, uid, hash string) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE users SET password_hash = ? WHERE id = ? AND password_hash IS NOT NULL`, hash, uid)
		return err
	})
}

// SetRole changes a user's role and audits it when it changed.
func (s *Store) SetRole(ctx context.Context, uid string, role auth.Role, actor AuditEntry) error {
	if role != auth.RoleUser && role != auth.RoleAdmin {
		return fmt.Errorf("unknown role %q", role)
	}
	return s.db.Tx(ctx, func(tx *sql.Tx) error { return setRoleTx(ctx, tx, uid, role, actor, s.now()) })
}

func setRoleTx(ctx context.Context, tx *sql.Tx, uid string, role auth.Role, actor AuditEntry, now time.Time) error {
	var old string
	if err := tx.QueryRowContext(ctx, `SELECT role FROM users WHERE id = ?`, uid).Scan(&old); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if old == string(role) {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE users SET role = ?, updated_at = ? WHERE id = ?`, string(role), db.Millis(now), uid); err != nil {
		return err
	}
	actor.Action, actor.Target = "user.role_change", userTarget(uid)
	actor.Details = mergeDetails(actor.Details, map[string]any{"from": old, "to": string(role)})
	return auditTx(ctx, tx, actor, now)
}

// lastActiveAdminTx reports whether uid is the only active admin.
func lastActiveAdminTx(ctx context.Context, q queryer, uid string) (bool, error) {
	var role, status string
	err := q.QueryRowContext(ctx, `SELECT role, status FROM users WHERE id = ?`, uid).Scan(&role, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	if err != nil {
		return false, err
	}
	if role != string(auth.RoleAdmin) || status != StatusActive {
		return false, nil
	}
	var others int
	if err := q.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE role = 'admin' AND status = 'active' AND id != ?`, uid).Scan(&others); err != nil {
		return false, err
	}
	return others == 0, nil
}

func (s *Store) touchLoginTx(ctx context.Context, tx *sql.Tx, uid string) error {
	_, err := tx.ExecContext(ctx, `UPDATE users SET last_login_at = ? WHERE id = ?`, db.Millis(s.now()), uid)
	return err
}

func userTarget(id string) string { return "user:" + id }

// Secrets: 256-bit random values, URL-safe base64; only their SHA-256 is stored.

func newSecret() (raw string, hash []byte) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand never fails on supported platforms
	}
	raw = base64.RawURLEncoding.EncodeToString(b)
	return raw, hashSecret(raw)
}

func hashSecret(raw string) []byte {
	h := sha256.Sum256([]byte(raw))
	return h[:]
}

// validSecretShape rejects obviously malformed tokens before any lookup.
func validSecretShape(raw string) bool {
	if len(raw) != 43 {
		return false
	}
	_, err := base64.RawURLEncoding.DecodeString(raw)
	return err == nil
}

func mergeDetails(a, b map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		out[k] = v
	}
	return out
}

// ResetPassword sets uid's password (the admin CLI's recovery path): the
// new hash, must_change_password when mustChange (a temporary password the
// admin hands over), every session ended, all in one transaction. The
// caller kicks the user's sockets after it returns.
func (s *Store) ResetPassword(ctx context.Context, uid, hash string, mustChange bool, actor AuditEntry) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE users SET password_hash = ?, must_change_password = ?, updated_at = ? WHERE id = ?`,
			hash, boolInt(mustChange), db.Millis(s.now()), uid)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, uid); err != nil {
			return err
		}
		actor.Action, actor.Target = "user.password_reset", userTarget(uid)
		actor.Details = mergeDetails(actor.Details, map[string]any{"mustChange": mustChange})
		return auditTx(ctx, tx, actor, s.now())
	})
}
