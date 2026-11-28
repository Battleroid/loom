package avatars

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"

	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/db"
)

// Querier is what the read helpers need: a *sql.DB or *sql.Tx.
type Querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// Path is the URL of userID's avatar at size (SizeSmall or SizeLarge),
// versioned by hash so it can be cached for good.
func Path(userID string, size int, hash string) string {
	return "/avatars/" + userID + "/" + strconv.Itoa(size) + "?v=" + hash
}

// URL is the small (64 px) avatar URL for userID, or "" when they have none.
// This is the `avatar` value of tickets, awareness and member lists; the
// canvas and templates show it at up to 44 px.
func URL(ctx context.Context, q Querier, userID string) string {
	var hash string
	if err := q.QueryRowContext(ctx, `SELECT hash FROM user_avatars WHERE user_id = ?`, userID).Scan(&hash); err != nil {
		return ""
	}
	return Path(userID, SizeSmall, hash)
}

// Own is userID's avatar URLs at 64 and 256 px from one query, or "", "" when
// they have none: the header shows the small one, Settings the large one.
func Own(ctx context.Context, q Querier, userID string) (small, large string) {
	var hash string
	if err := q.QueryRowContext(ctx, `SELECT hash FROM user_avatars WHERE user_id = ?`, userID).Scan(&hash); err != nil {
		return "", ""
	}
	return Path(userID, SizeSmall, hash), Path(userID, SizeLarge, hash)
}

// URLs is URL for many users at once. Users with no avatar are absent.
func URLs(ctx context.Context, q Querier, userIDs []string) map[string]string {
	out := map[string]string{}
	if len(userIDs) == 0 {
		return out
	}
	// A member list is small; chunking keeps it under SQLite's variable limit anyway.
	for len(userIDs) > 0 {
		n := min(len(userIDs), 500)
		chunk := userIDs[:n]
		userIDs = userIDs[n:]
		args := make([]any, n)
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := q.QueryContext(ctx, `SELECT user_id, hash FROM user_avatars WHERE user_id IN (?`+strings.Repeat(",?", n-1)+`)`, args...)
		if err != nil {
			return out
		}
		for rows.Next() {
			var id, hash string
			if rows.Scan(&id, &hash) == nil {
				out[id] = Path(id, SizeSmall, hash)
			}
		}
		_ = rows.Close()
	}
	return out
}

type row struct {
	hash, mime    string
	img256, img64 []byte
}

func (s *Service) get(ctx context.Context, userID string) (*row, error) {
	var r row
	err := s.d.DB.R.QueryRowContext(ctx, `SELECT hash, mime, img256, img64 FROM user_avatars WHERE user_id = ?`, userID).
		Scan(&r.hash, &r.mime, &r.img256, &r.img64)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &r, err
}

func (s *Service) hashOf(ctx context.Context, userID string) (string, error) {
	var h string
	err := s.d.DB.R.QueryRowContext(ctx, `SELECT hash FROM user_avatars WHERE user_id = ?`, userID).Scan(&h)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return h, err
}

// set stores res as userID's avatar and audits it, in one transaction.
func (s *Service) set(ctx context.Context, userID string, res Result, audit accounts.AuditEntry) error {
	return s.d.DB.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO user_avatars (user_id, hash, mime, img256, img64, updated_at) VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (user_id) DO UPDATE SET hash = excluded.hash, mime = excluded.mime, img256 = excluded.img256, img64 = excluded.img64, updated_at = excluded.updated_at`,
			userID, res.Hash, res.Mime, res.Img256, res.Img64, db.Millis(s.d.Now())); err != nil {
			return err
		}
		return accounts.AuditTx(ctx, tx, audit)
	})
}

// remove deletes userID's avatar. It reports whether there was one.
func (s *Service) remove(ctx context.Context, userID string, audit accounts.AuditEntry) (bool, error) {
	had := false
	err := s.d.DB.Tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM user_avatars WHERE user_id = ?`, userID)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		if had = n > 0; !had {
			return nil
		}
		return accounts.AuditTx(ctx, tx, audit)
	})
	return had, err
}
