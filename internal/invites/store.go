// Package invites implements site invites: an admin makes a one-time link
// (or has it mailed), and whoever opens it picks a username and password, or
// continues with SSO, and gets an account (docs/admin.md). The admin pages
// that list and make invites live in internal/admin; this package owns the
// store, the admin API and the public redeem page at /invite/{token}.
package invites

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"time"

	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/db"
	"github.com/Battleroid/loom/internal/ids"
)

// Kinds of invite.
const (
	KindLink  = "link"  // the admin copies the URL and hands it over
	KindEmail = "email" // the URL is mailed to Email
)

// States an invite is in, as the admin list shows it.
const (
	StatePending = "pending"
	StateUsed    = "used"
	StateRevoked = "revoked"
	StateExpired = "expired"
)

// Errors callers branch on.
var (
	ErrNotFound   = errors.New("invites: not found")
	ErrNotPending = errors.New("invites: already used or revoked")
)

// Invite is one invites row with the names it points at.
type Invite struct {
	ID            string     `json:"id"`
	Kind          string     `json:"kind"`
	Email         string     `json:"email"`
	Role          string     `json:"role"`
	Next          string     `json:"next"`
	CreatedBy     string     `json:"createdBy"`
	CreatedByName string     `json:"createdByName"`
	CreatedAt     time.Time  `json:"createdAt"`
	ExpiresAt     *time.Time `json:"expiresAt"`
	SentAt        *time.Time `json:"sentAt"`
	UsedAt        *time.Time `json:"usedAt"`
	UsedBy        string     `json:"usedBy"`
	UsedByName    string     `json:"usedByName"`
	RevokedAt     *time.Time `json:"revokedAt"`
	State         string     `json:"state"`
}

// Pending reports whether the invite can still be redeemed.
func (i *Invite) Pending() bool { return i.State == StatePending }

// NewInvite describes an invite to make.
type NewInvite struct {
	Kind    string
	Email   string // normalised, or ""
	Role    auth.Role
	Next    string        // a web.SafeNext path, or ""
	Expires time.Duration // 0: never
}

// Store reads and writes invites. It implements accounts.Invites.
type Store struct {
	db  *db.DB
	now func() time.Time
}

// NewStore returns a store on d.
func NewStore(d *db.DB) *Store { return &Store{db: d, now: time.Now} }

var _ accounts.Invites = (*Store)(nil)

// Tokens are 256-bit random values, URL-safe base64 (43 characters); only
// their SHA-256 is stored.
func newToken() (raw string, hash []byte) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand never fails on supported platforms
	}
	raw = base64.RawURLEncoding.EncodeToString(b)
	return raw, hashToken(raw)
}

func hashToken(raw string) []byte {
	h := sha256.Sum256([]byte(raw))
	return h[:]
}

// ValidShape rejects malformed tokens before any lookup.
func ValidShape(raw string) bool {
	if len(raw) != 43 {
		return false
	}
	_, err := base64.RawURLEncoding.DecodeString(raw)
	return err == nil
}

const cols = `i.id, i.kind, i.email, i.role, i.next, coalesce(i.created_by, ''), coalesce(nullif(c.display_name, ''), c.username, ''),
	i.created_at, i.expires_at, i.sent_at, i.used_at, coalesce(i.used_by, ''), coalesce(nullif(u.display_name, ''), u.username, ''), i.revoked_at
	FROM invites i LEFT JOIN users c ON c.id = i.created_by LEFT JOIN users u ON u.id = i.used_by`

type scanner interface{ Scan(dest ...any) error }

func (s *Store) scan(row scanner) (*Invite, error) {
	var (
		in                           Invite
		created                      int64
		expires, sent, used, revoked sql.NullInt64
	)
	err := row.Scan(&in.ID, &in.Kind, &in.Email, &in.Role, &in.Next, &in.CreatedBy, &in.CreatedByName,
		&created, &expires, &sent, &used, &in.UsedBy, &in.UsedByName, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	in.CreatedAt, in.ExpiresAt, in.SentAt, in.UsedAt, in.RevokedAt = db.Time(created), db.NullTime(expires), db.NullTime(sent), db.NullTime(used), db.NullTime(revoked)
	switch {
	case in.UsedAt != nil:
		in.State = StateUsed
	case in.RevokedAt != nil:
		in.State = StateRevoked
	case in.ExpiresAt != nil && !s.now().Before(*in.ExpiresAt):
		in.State = StateExpired
	default:
		in.State = StatePending
	}
	return &in, nil
}

// Create makes an invite and audits it (invite.create). The raw token is
// returned once and never stored.
func (s *Store) Create(ctx context.Context, ni NewInvite, actor accounts.AuditEntry) (*Invite, string, error) {
	if ni.Kind != KindLink && ni.Kind != KindEmail {
		return nil, "", errors.New("invites: unknown kind")
	}
	if ni.Role == "" {
		ni.Role = auth.RoleUser
	}
	if ni.Role != auth.RoleUser && ni.Role != auth.RoleAdmin {
		return nil, "", errors.New("invites: unknown role")
	}
	id := ids.New()
	raw, hash := newToken()
	now := s.now()
	var expires any
	if ni.Expires > 0 {
		expires = db.Millis(now.Add(ni.Expires))
	}
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO invites (id, token_hash, kind, email, role, next, created_by, created_at, expires_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, id, hash, ni.Kind, ni.Email, string(ni.Role), ni.Next, nullStr(actor.ActorUserID), db.Millis(now), expires); err != nil {
			return err
		}
		a := actor
		a.Action, a.Target = "invite.create", "invite:"+id
		a.Details = map[string]any{"kind": ni.Kind, "role": ni.Role}
		if ni.Email != "" {
			a.Details["email"] = ni.Email
		}
		if ni.Expires > 0 {
			a.Details["expiresIn"] = int64(ni.Expires.Seconds())
		}
		return accounts.AuditTx(ctx, tx, a)
	})
	if err != nil {
		return nil, "", err
	}
	in, err := s.Get(ctx, id)
	return in, raw, err
}

// Get returns one invite.
func (s *Store) Get(ctx context.Context, id string) (*Invite, error) {
	return s.scan(s.db.R.QueryRowContext(ctx, `SELECT `+cols+` WHERE i.id = ?`, id))
}

// List returns every invite, newest first.
func (s *Store) List(ctx context.Context) ([]Invite, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT `+cols+` ORDER BY i.created_at DESC, i.id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Invite{}
	for rows.Next() {
		in, err := s.scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *in)
	}
	return out, rows.Err()
}

// Lookup returns the pending invite for a raw token, or
// accounts.ErrInviteInvalid for anything else.
func (s *Store) Lookup(ctx context.Context, token string) (*Invite, error) {
	if !ValidShape(token) {
		return nil, accounts.ErrInviteInvalid
	}
	in, err := s.scan(s.db.R.QueryRowContext(ctx, `SELECT `+cols+` WHERE i.token_hash = ?`, hashToken(token)))
	if errors.Is(err, ErrNotFound) || (err == nil && !in.Pending()) {
		return nil, accounts.ErrInviteInvalid
	}
	return in, err
}

// Revoke ends a pending invite and audits it (invite.revoke).
func (s *Store) Revoke(ctx context.Context, id string, actor accounts.AuditEntry) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		now := db.Millis(s.now())
		res, err := tx.ExecContext(ctx, `UPDATE invites SET revoked_at = ?, revoked_by = ? WHERE id = ? AND used_at IS NULL AND revoked_at IS NULL`,
			now, nullStr(actor.ActorUserID), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			var exists bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM invites WHERE id = ?)`, id).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				return ErrNotFound
			}
			return ErrNotPending
		}
		a := actor
		a.Action, a.Target = "invite.revoke", "invite:"+id
		return accounts.AuditTx(ctx, tx, a)
	})
}

// Delete removes an invite that never went out (an email the sender
// refused). Only a pending, unsent row goes.
func (s *Store) Delete(ctx context.Context, id string) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM invites WHERE id = ? AND used_at IS NULL AND sent_at IS NULL`, id)
		return err
	})
}

// MarkSent records that the invite's email was handed to the sender, and
// audits it (invite.send).
func (s *Store) MarkSent(ctx context.Context, id string, actor accounts.AuditEntry) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE invites SET sent_at = ? WHERE id = ?`, db.Millis(s.now()), id); err != nil {
			return err
		}
		a := actor
		a.Action, a.Target = "invite.send", "invite:"+id
		return accounts.AuditTx(ctx, tx, a)
	})
}

// ClaimTx implements accounts.Invites: one conditional UPDATE, so two
// redemptions of the same token can't both win.
func (s *Store) ClaimTx(ctx context.Context, tx *sql.Tx, token string, now time.Time) (*accounts.InviteClaim, error) {
	if !ValidShape(token) {
		return nil, accounts.ErrInviteInvalid
	}
	ms := db.Millis(now)
	var (
		c    accounts.InviteClaim
		role string
	)
	err := tx.QueryRowContext(ctx, `UPDATE invites SET used_at = ?
		WHERE token_hash = ? AND used_at IS NULL AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > ?)
		RETURNING id, kind, email, role, next`, ms, hashToken(token), ms).Scan(&c.ID, &c.Kind, &c.Email, &role, &c.Next)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, accounts.ErrInviteInvalid
	}
	if err != nil {
		return nil, err
	}
	c.Role = auth.Role(role)
	return &c, nil
}

// UsedByTx implements accounts.Invites.
func (s *Store) UsedByTx(ctx context.Context, tx *sql.Tx, inviteID, uid string) error {
	_, err := tx.ExecContext(ctx, `UPDATE invites SET used_by = ? WHERE id = ?`, uid, inviteID)
	return err
}

func nullStr(v string) any {
	if v == "" {
		return nil
	}
	return v
}
