package keys

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/db"
	"github.com/Battleroid/loom/internal/ids"
)

// Errors callers branch on.
var (
	ErrNotFound    = errors.New("key not found")
	ErrTooManyKeys = fmt.Errorf("you have %d active keys; revoke one first", MaxActiveKeys)
)

// MaxActiveKeys caps the unrevoked, unexpired keys one user may hold.
const MaxActiveKeys = 50

// MaxNameLen is the longest key name, in characters.
const MaxNameLen = 64

// useAuditEvery throttles the key.use audit row: at most one per key per hour.
const useAuditEvery = time.Hour

// Key statuses.
const (
	StatusActive  = "active"
	StatusExpired = "expired"
	StatusRevoked = "revoked"
)

// Key is one api_keys row. The token is never kept, only its hash.
type Key struct {
	ID           string
	UserID       string
	Name         string
	Hint         string
	Scopes       []auth.Scope
	CreatedAt    time.Time
	ExpiresAt    *time.Time
	LastUsedAt   *time.Time
	LastUsedIP   string
	RevokedAt    *time.Time
	useAuditedAt *time.Time

	hash []byte
	// owner, set by byHash
	username    string
	ownerActive bool
}

// Status is active, expired or revoked at now.
func (k *Key) Status(now time.Time) string {
	switch {
	case k.RevokedAt != nil:
		return StatusRevoked
	case k.ExpiresAt != nil && !k.ExpiresAt.After(now):
		return StatusExpired
	}
	return StatusActive
}

// NewKey is a validated key to create.
type NewKey struct {
	Name      string
	Scopes    []auth.Scope
	ExpiresAt *time.Time
}

// Store reads and writes keys. Last use is kept in memory and written by
// Flush, so authenticating a request never writes to the database.
type Store struct {
	db  *db.DB
	now func() time.Time

	mu      sync.Mutex
	pending map[string]usage
	audited map[string]int64 // key id → unix ms of the last key.use queued
}

type usage struct {
	at     int64 // unix ms
	ip     string
	userID string
	audit  bool // write a key.use row with this use
}

// NewStore returns a store on d. now may be nil (time.Now).
func NewStore(d *db.DB, now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	return &Store{db: d, now: now, pending: map[string]usage{}, audited: map[string]int64{}}
}

const keyCols = `k.id, k.user_id, k.name, k.hint, k.scopes, k.created_at, k.expires_at, k.last_used_at, k.last_used_ip, k.use_audited_at, k.revoked_at, k.token_hash`

type scanner interface{ Scan(dest ...any) error }

func scanKey(row scanner, extra ...any) (*Key, error) {
	var (
		k                           Key
		scopes                      string
		exp, used, audited, revoked sql.NullInt64
		ip                          sql.NullString
		created                     int64
	)
	dest := append([]any{&k.ID, &k.UserID, &k.Name, &k.Hint, &scopes, &created, &exp, &used, &ip, &audited, &revoked, &k.hash}, extra...)
	if err := row.Scan(dest...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	var names []string
	if err := json.Unmarshal([]byte(scopes), &names); err != nil {
		return nil, fmt.Errorf("key %s scopes: %w", k.ID, err)
	}
	for _, n := range names {
		// A scope this build doesn't know is dropped, never granted.
		if s := auth.Scope(n); s.Valid() {
			k.Scopes = append(k.Scopes, s)
		}
	}
	k.CreatedAt = db.Time(created)
	k.ExpiresAt, k.LastUsedAt, k.useAuditedAt, k.RevokedAt = optTime(exp), optTime(used), optTime(audited), optTime(revoked)
	k.LastUsedIP = ip.String
	return &k, nil
}

func optTime(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := db.Time(v.Int64)
	return &t
}

// byHash loads the key with this token hash (any status) and its owner.
func (s *Store) byHash(ctx context.Context, hash []byte) (*Key, error) {
	var status, name string
	row := s.db.R.QueryRowContext(ctx, `SELECT `+keyCols+`, u.username, u.status
		FROM api_keys k JOIN users u ON u.id = k.user_id WHERE k.token_hash = ?`, hash)
	k, err := scanKey(row, &name, &status)
	if err != nil {
		return nil, err
	}
	k.username, k.ownerActive = name, status == "active"
	return k, nil
}

// Get loads one of userID's keys.
func (s *Store) Get(ctx context.Context, userID, id string) (*Key, error) {
	k, err := scanKey(s.db.R.QueryRowContext(ctx, `SELECT `+keyCols+` FROM api_keys k WHERE k.id = ? AND k.user_id = ?`, id, userID))
	if err == nil {
		s.mergeUsage(k)
	}
	return k, err
}

// List returns userID's keys, newest first, with unflushed last use applied.
func (s *Store) List(ctx context.Context, userID string) ([]*Key, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT `+keyCols+` FROM api_keys k WHERE k.user_id = ? ORDER BY k.created_at DESC, k.id DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []*Key{}
	for rows.Next() {
		k, err := scanKey(rows)
		if err != nil {
			return nil, err
		}
		s.mergeUsage(k)
		out = append(out, k)
	}
	return out, rows.Err()
}

// Create stores a new key for userID and returns the token, which is never
// stored and cannot be shown again. It is audited as key.create.
func (s *Store) Create(ctx context.Context, userID string, nk NewKey, actor accounts.AuditEntry) (string, *Key, error) {
	if nk.Name == "" || len(nk.Scopes) == 0 {
		return "", nil, errors.New("keys: name and scopes are required")
	}
	scopes := make([]string, len(nk.Scopes))
	for i, sc := range nk.Scopes {
		if !sc.Valid() {
			return "", nil, fmt.Errorf("keys: invalid scope %q", sc)
		}
		scopes[i] = string(sc)
	}
	scopesJSON, _ := json.Marshal(scopes)
	now := s.now()
	var exp any
	if nk.ExpiresAt != nil {
		exp = db.Millis(*nk.ExpiresAt)
	}
	token, hash := newToken()
	id := ids.New()
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		var active int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM api_keys WHERE user_id = ? AND revoked_at IS NULL
			AND (expires_at IS NULL OR expires_at > ?)`, userID, db.Millis(now)).Scan(&active); err != nil {
			return err
		}
		if active >= MaxActiveKeys {
			return ErrTooManyKeys
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO api_keys (id, user_id, name, token_hash, hint, scopes, created_at, expires_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, id, userID, nk.Name, hash, hint(token), string(scopesJSON), db.Millis(now), exp); err != nil {
			return err
		}
		actor.Action, actor.Target = "key.create", "key:"+id
		details := map[string]any{"name": nk.Name, "scopes": scopes}
		if nk.ExpiresAt != nil {
			details["expiresIn"] = int64(nk.ExpiresAt.Sub(now).Round(time.Second) / time.Second) // the audit table shows it in words
		}
		actor.Details = details
		return accounts.AuditTx(ctx, tx, actor)
	})
	if err != nil {
		return "", nil, err
	}
	k, err := scanKey(s.db.W.QueryRowContext(ctx, `SELECT `+keyCols+` FROM api_keys k WHERE k.id = ?`, id))
	return token, k, err
}

// Revoke ends one of userID's keys at once, audited as key.revoke.
// Revoking a revoked key is a no-op.
func (s *Store) Revoke(ctx context.Context, userID, id string, actor accounts.AuditEntry) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		var (
			revoked sql.NullInt64
			name    string
		)
		err := tx.QueryRowContext(ctx, `SELECT revoked_at, name FROM api_keys WHERE id = ? AND user_id = ?`, id, userID).Scan(&revoked, &name)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil || revoked.Valid {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE api_keys SET revoked_at = ? WHERE id = ?`, db.Millis(s.now()), id); err != nil {
			return err
		}
		actor.Action, actor.Target, actor.Details = "key.revoke", "key:"+id, map[string]any{"name": name}
		return accounts.AuditTx(ctx, tx, actor)
	})
}

// RevokeAllForUser revokes every live key of userID inside tx and audits it
// as key.revoke_all with the reason. The migration's triggers already do
// this when a password changes or an account is disabled; this is for
// other callers (for example an MFA reset). It returns how many it revoked.
func (s *Store) RevokeAllForUser(ctx context.Context, tx *sql.Tx, userID, reason string, actor accounts.AuditEntry) (int, error) {
	res, err := tx.ExecContext(ctx, `UPDATE api_keys SET revoked_at = ? WHERE user_id = ? AND revoked_at IS NULL`, db.Millis(s.now()), userID)
	if err != nil {
		return 0, fmt.Errorf("revoke keys: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return 0, nil
	}
	actor.Action, actor.Target = "key.revoke_all", "user:"+userID
	actor.Details = map[string]any{"reason": reason, "keys": n}
	return int(n), accounts.AuditTx(ctx, tx, actor)
}

// touch records a use of k in memory, and marks it for a key.use audit row
// when the key has none in the last hour.
func (s *Store) touch(k *Key, at time.Time, ip string) {
	ms := db.Millis(at)
	s.mu.Lock()
	defer s.mu.Unlock()
	last := s.audited[k.ID]
	if k.useAuditedAt != nil {
		last = max(last, db.Millis(*k.useAuditedAt))
	}
	u := s.pending[k.ID]
	if ms-last >= useAuditEvery.Milliseconds() {
		u.audit = true
		s.audited[k.ID] = ms
	}
	u.at, u.ip, u.userID = ms, ip, k.UserID
	s.pending[k.ID] = u
}

func (s *Store) mergeUsage(k *Key) {
	s.mu.Lock()
	u, ok := s.pending[k.ID]
	s.mu.Unlock()
	if ok && (k.LastUsedAt == nil || db.Millis(*k.LastUsedAt) < u.at) {
		t := db.Time(u.at)
		k.LastUsedAt, k.LastUsedIP = &t, u.ip
	}
}

// Flush writes batched last use, and the key.use audit rows it owes, in
// one transaction.
func (s *Store) Flush(ctx context.Context) error {
	s.mu.Lock()
	batch := s.pending
	s.pending = map[string]usage{}
	s.mu.Unlock()
	if len(batch) == 0 {
		return nil
	}
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		stmt, err := tx.PrepareContext(ctx, `UPDATE api_keys SET last_used_at = ?, last_used_ip = ?
			WHERE id = ? AND (last_used_at IS NULL OR last_used_at < ?)`)
		if err != nil {
			return err
		}
		defer func() { _ = stmt.Close() }()
		for id, u := range batch {
			var ip any
			if u.ip != "" {
				ip = u.ip
			}
			if _, err := stmt.ExecContext(ctx, u.at, ip, id, u.at); err != nil {
				return err
			}
			if !u.audit {
				continue
			}
			if _, err := tx.ExecContext(ctx, `UPDATE api_keys SET use_audited_at = ? WHERE id = ?`, u.at, id); err != nil {
				return err
			}
			if err := accounts.AuditTx(ctx, tx, accounts.AuditEntry{ActorUserID: u.userID, IP: u.ip, Action: "key.use", Target: "key:" + id}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		// Put the batch back so a transient failure loses nothing.
		s.mu.Lock()
		for id, u := range batch {
			cur, ok := s.pending[id]
			if !ok || cur.at < u.at {
				u.audit = u.audit || cur.audit
				s.pending[id] = u
			} else {
				cur.audit = cur.audit || u.audit
				s.pending[id] = cur
			}
		}
		s.mu.Unlock()
	}
	return err
}

// pendingCount reports how many keys have an unwritten last use (tests).
func (s *Store) pendingCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.pending)
}
