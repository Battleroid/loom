package unfurl

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Battleroid/loom/internal/db"
)

// Cache lifetimes.
const (
	TTL       = 7 * 24 * time.Hour // a good preview
	FailedTTL = time.Hour          // a card built from the URL alone
)

// Status values.
const (
	StatusOK     = "ok"
	StatusFailed = "failed"
)

// Row is one stored unfurl.
type Row struct {
	ID        string
	Key       string
	Status    string
	Data      Unfurl
	FetchedAt time.Time
	ExpiresAt time.Time
}

// Asset is one re-hosted file.
type Asset struct {
	ID       string
	UnfurlID string
	Kind     string // image, video, icon
	Mime     string
	Size     int64
	W, H     int
	SHA256   string
	Source   string
	Created  time.Time
}

// Store is the unfurl tables.
type Store struct{ db *db.DB }

func hashKey(k string) string {
	s := sha256.Sum256([]byte(k))
	return hex.EncodeToString(s[:])
}

const rowCols = `id, url_key, status, json, fetched_at, expires_at`

func scanRow(sc interface{ Scan(...any) error }) (*Row, error) {
	var r Row
	var js string
	var fetched, expires int64
	if err := sc.Scan(&r.ID, &r.Key, &r.Status, &js, &fetched, &expires); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(js), &r.Data); err != nil {
		return nil, fmt.Errorf("unfurl %s: %w", r.ID, err)
	}
	r.Data.ID = r.ID
	if r.Data.Media == nil {
		r.Data.Media = []Media{}
	}
	r.FetchedAt, r.ExpiresAt = time.UnixMilli(fetched), time.UnixMilli(expires)
	return &r, nil
}

// ByKey finds the unfurl for a cache key (nil if none).
func (s *Store) ByKey(ctx context.Context, key string) (*Row, error) {
	// imported = 0: a preview from an import archive is private to the boards
	// that reference it and never answers a lookup by URL (O1).
	r, err := scanRow(s.db.R.QueryRowContext(ctx, `SELECT `+rowCols+` FROM unfurls WHERE url_key = ? AND imported = 0`, hashKey(key)))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return r, err
}

// ByID finds an unfurl (nil if none).
func (s *Store) ByID(ctx context.Context, id string) (*Row, error) {
	r, err := scanRow(s.db.R.QueryRowContext(ctx, `SELECT `+rowCols+` FROM unfurls WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return r, err
}

// Assets lists an unfurl's assets.
func (s *Store) Assets(ctx context.Context, unfurlID string) ([]Asset, error) {
	return assets(ctx, s.db.R, unfurlID)
}

func assets(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, unfurlID string) ([]Asset, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, unfurl_id, kind, mime, size, w, h, sha256, source_url, created_at FROM unfurl_assets WHERE unfurl_id = ?`, unfurlID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Asset
	for rows.Next() {
		a, err := scanAsset(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

func scanAsset(sc interface{ Scan(...any) error }) (*Asset, error) {
	var a Asset
	var created int64
	if err := sc.Scan(&a.ID, &a.UnfurlID, &a.Kind, &a.Mime, &a.Size, &a.W, &a.H, &a.SHA256, &a.Source, &created); err != nil {
		return nil, err
	}
	a.Created = time.UnixMilli(created)
	return &a, nil
}

// Asset finds one asset (nil if none).
func (s *Store) Asset(ctx context.Context, id string) (*Asset, error) {
	a, err := scanAsset(s.db.R.QueryRowContext(ctx, `SELECT id, unfurl_id, kind, mime, size, w, h, sha256, source_url, created_at FROM unfurl_assets WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return a, err
}

// errRaced means another writer changed the URL's preview while this one
// was being built: the purge's Collect deleted the row being refreshed or
// linked, or a different row for the same URL was stored first. The
// caller looks the URL up again.
var errRaced = errors.New("unfurl: preview changed concurrently")

// Save writes an unfurl and replaces its asset set with keep (rows already
// stored are left alone, new ones inserted). exists says r.ID was read from
// the store (a refresh); otherwise it is new. In one transaction it checks
// that the URL's row is still r.ID (or, for a new one, that there is none),
// else returns errRaced with nothing written. It returns the assets that
// are no longer used, whose files the caller removes after commit.
func (s *Store) Save(ctx context.Context, r *Row, exists bool, url, provider, by string, keep []Asset, now time.Time) (dropped []Asset, err error) {
	js, err := json.Marshal(r.Data)
	if err != nil {
		return nil, err
	}
	keepIDs := map[string]bool{}
	for _, a := range keep {
		keepIDs[a.ID] = true
	}
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		dropped = nil
		var cur string
		switch err := tx.QueryRowContext(ctx, `SELECT id FROM unfurls WHERE url_key = ?`, hashKey(r.Key)).Scan(&cur); {
		case errors.Is(err, sql.ErrNoRows):
			if exists {
				return errRaced // collected while it was refetched
			}
		case err != nil:
			return err
		case cur != r.ID:
			return errRaced // another preview for the URL won
		}
		// An imported row is never refreshed in place: none of its fields
		// or assets may carry into a fetched preview (O1). Its url_key is
		// never a hash, so the lookup above cannot find it; this is the
		// belt to those braces.
		var imported bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM unfurls WHERE id = ? AND imported = 1)`, r.ID).Scan(&imported); err != nil {
			return err
		}
		if imported {
			return errRaced
		}
		old, err := assets(ctx, tx, r.ID)
		if err != nil {
			return err
		}
		oldIDs := map[string]bool{}
		for _, a := range old {
			oldIDs[a.ID] = true
			if !keepIDs[a.ID] {
				dropped = append(dropped, a)
			}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO unfurls (id, url_key, url, provider, json, status, fetched_at, expires_at, created_at, created_by)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (id) DO UPDATE SET json = excluded.json, status = excluded.status, url = excluded.url,
				fetched_at = excluded.fetched_at, expires_at = excluded.expires_at`,
			r.ID, hashKey(r.Key), url, provider, string(js), r.Status, r.FetchedAt.UnixMilli(), r.ExpiresAt.UnixMilli(), now.UnixMilli(), by)
		if err != nil {
			return err
		}
		for _, a := range dropped {
			if _, err := tx.ExecContext(ctx, `DELETE FROM unfurl_assets WHERE id = ?`, a.ID); err != nil {
				return err
			}
		}
		for _, a := range keep {
			if oldIDs[a.ID] {
				continue
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO unfurl_assets (id, unfurl_id, kind, mime, size, w, h, sha256, source_url, created_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, a.ID, r.ID, a.Kind, a.Mime, a.Size, a.W, a.H, a.SHA256, a.Source, now.UnixMilli()); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return dropped, nil
}

// SetExpiry moves an unfurl's next refetch (a failed refresh keeps the old
// preview and tries again later).
func (s *Store) SetExpiry(ctx context.Context, id string, at time.Time) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE unfurls SET expires_at = ? WHERE id = ? AND imported = 0`, at.UnixMilli(), id)
		return err
	})
}

// AddBoard records that an editor unfurled id for board. errRaced: the
// purge's Collect deleted the unfurl since it was looked up.
func (s *Store) AddBoard(ctx context.Context, id, board, by string, now time.Time) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM unfurls WHERE id = ?`, id).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return errRaced
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO unfurl_boards (unfurl_id, board_id, added_by, added_at) VALUES (?, ?, ?, ?)
			ON CONFLICT DO NOTHING`, id, board, by, now.UnixMilli())
		return err
	})
}

// maxCandidateBoards bounds the access check's board walk.
const maxCandidateBoards = 200

// Boards lists the boards that may show unfurl id: those whose snapshot
// references it, and those an editor unfurled it for.
func (s *Store) Boards(ctx context.Context, id string) ([]string, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT board_id FROM doc_refs WHERE kind = 'unfurl' AND ref_id = ?
		UNION SELECT board_id FROM unfurl_boards WHERE unfurl_id = ? LIMIT ?`, id, id, maxCandidateBoards)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var b string
		if err := rows.Scan(&b); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// BoardShows reports whether board references unfurl id (a snapshot ref or
// an unfurl request for it).
func (s *Store) BoardShows(ctx context.Context, id, board string) (bool, error) {
	var n int
	err := s.db.R.QueryRowContext(ctx, `SELECT
		EXISTS (SELECT 1 FROM doc_refs WHERE board_id = ? AND kind = 'unfurl' AND ref_id = ?) OR
		EXISTS (SELECT 1 FROM unfurl_boards WHERE unfurl_id = ? AND board_id = ?)`, board, id, id, board).Scan(&n)
	return n == 1, err
}

// BoardUnfurls lists the unfurls a board shows (snapshot refs and unfurl
// requests), for the purge of a deleted board.
func (s *Store) BoardUnfurls(ctx context.Context, board string) ([]string, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT ref_id FROM doc_refs WHERE board_id = ? AND kind = 'unfurl'
		UNION SELECT unfurl_id FROM unfurl_boards WHERE board_id = ?`, board, board)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// deleteUnreferenced deletes unfurl id (and, by cascade, its assets) when no
// board shows it any more and no library item holds it, and returns the asset ids whose files to remove.
func (s *Store) deleteUnreferenced(ctx context.Context, id string) (assets []string, deleted bool, err error) {
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT id FROM unfurl_assets WHERE unfurl_id = ?`, id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var a string
			if err := rows.Scan(&a); err != nil {
				_ = rows.Close()
				return err
			}
			assets = append(assets, a)
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM unfurls WHERE id = ?
			AND NOT EXISTS (SELECT 1 FROM doc_refs WHERE kind = 'unfurl' AND ref_id = ?)
			AND NOT EXISTS (SELECT 1 FROM unfurl_boards WHERE unfurl_id = ?)
			AND NOT EXISTS (SELECT 1 FROM library_items WHERE unfurl_id = ?)`, id, id, id, id)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		deleted = n == 1
		return nil
	})
	if !deleted {
		assets = nil
	}
	return assets, deleted, err
}
