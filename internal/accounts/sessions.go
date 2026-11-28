package accounts

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/db"
)

// Session lifetimes.
const (
	SessionIdle     = 30 * 24 * time.Hour // unused this long: signed out
	SessionAbsolute = 90 * 24 * time.Hour // signed out this long after sign-in regardless of use
	seenThrottle    = 5 * time.Minute     // last_seen moves at most this often per session
)

// Sessions stores browser sessions. last_seen updates are kept in memory and
// written in batches by Flush, so a request never causes a write.
type Sessions struct {
	db  *db.DB
	now func() time.Time

	mu      sync.Mutex
	pending map[string]int64 // hash (raw bytes as string) -> last seen, unix ms
}

// NewSessions returns a session store on d.
func NewSessions(d *db.DB) *Sessions {
	return &Sessions{db: d, now: time.Now, pending: map[string]int64{}}
}

// Create starts a session for uid inside tx and returns the cookie value.
// Each sign-in gets a new id, so a session id planted before sign-in is
// never promoted.
func (m *Sessions) Create(ctx context.Context, tx *sql.Tx, uid, ip, ua string) (string, error) {
	raw, hash := newSecret()
	now := m.now()
	if len(ua) > 300 {
		ua = ua[:300]
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO sessions (id, user_id, created_at, last_seen_at, expires_at, ip, user_agent)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, hash, uid, db.Millis(now), db.Millis(now), db.Millis(now.Add(SessionAbsolute)),
		nullStr(ip), nullStr(ua))
	return raw, err
}

// Principal resolves a cookie value. It returns ErrNotFound when the session
// does not exist, has expired, or belongs to a disabled user.
func (m *Sessions) Principal(ctx context.Context, raw string) (*auth.Principal, error) {
	if !validSecretShape(raw) {
		return nil, ErrNotFound
	}
	hash := hashSecret(raw)
	var (
		uid, username, role, status string
		seen, exp                   int64
		must                        bool
	)
	err := m.db.R.QueryRowContext(ctx, `SELECT s.user_id, s.last_seen_at, s.expires_at, u.username, u.role, u.status, u.must_change_password
		FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.id = ?`, hash).Scan(&uid, &seen, &exp, &username, &role, &status, &must)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	nowMs := db.Millis(m.now())
	key := string(hash)
	m.mu.Lock()
	if p, ok := m.pending[key]; ok && p > seen {
		seen = p
	}
	m.mu.Unlock()
	if nowMs >= exp || nowMs-seen >= SessionIdle.Milliseconds() || status != StatusActive {
		return nil, ErrNotFound
	}
	if nowMs-seen >= seenThrottle.Milliseconds() {
		m.mu.Lock()
		m.pending[key] = nowMs
		m.mu.Unlock()
	}
	return &auth.Principal{UserID: uid, Username: username, Role: auth.Role(role), SessionID: hex.EncodeToString(hash), MustChangePassword: must}, nil
}

// Flush writes batched last_seen updates.
func (m *Sessions) Flush(ctx context.Context) error {
	m.mu.Lock()
	batch := m.pending
	m.pending = map[string]int64{}
	m.mu.Unlock()
	if len(batch) == 0 {
		return nil
	}
	err := m.db.Tx(ctx, func(tx *sql.Tx) error {
		stmt, err := tx.PrepareContext(ctx, `UPDATE sessions SET last_seen_at = max(last_seen_at, ?) WHERE id = ?`)
		if err != nil {
			return err
		}
		defer func() { _ = stmt.Close() }()
		for k, seen := range batch {
			if _, err := stmt.ExecContext(ctx, seen, []byte(k)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		// Put the batch back so a transient failure loses nothing.
		m.mu.Lock()
		for k, v := range batch {
			if v > m.pending[k] {
				m.pending[k] = v
			}
		}
		m.mu.Unlock()
	}
	return err
}

// Delete ends one session by cookie value.
func (m *Sessions) Delete(ctx context.Context, raw string) error {
	if !validSecretShape(raw) {
		return nil
	}
	return m.db.Tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, hashSecret(raw))
		return err
	})
}

// RevokeAllTx ends every session of uid.
func (m *Sessions) RevokeAllTx(ctx context.Context, tx *sql.Tx, uid string) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, uid)
	return err
}

// Sweep deletes expired and idle sessions.
func (m *Sessions) Sweep(ctx context.Context) error {
	now := db.Millis(m.now())
	return m.db.Tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ? OR last_seen_at <= ?`, now, now-SessionIdle.Milliseconds())
		return err
	})
}

// Live counts uid's sessions that still work (not expired, not idle).
func (m *Sessions) Live(ctx context.Context, uid string) (int, error) {
	now := db.Millis(m.now())
	var n int
	err := m.db.R.QueryRowContext(ctx, `SELECT count(*) FROM sessions WHERE user_id = ? AND expires_at > ? AND last_seen_at > ?`,
		uid, now, now-SessionIdle.Milliseconds()).Scan(&n)
	return n, err
}
