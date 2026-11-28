package unfurl

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"time"

	"github.com/Battleroid/loom/internal/db"
)

// GC (C3), on the media GC's rules. A preview is kept while it is
// referenced: a snapshot's doc_refs list it (on any board, a soft-deleted
// one too), an unfurl request pins it for a board whose refs can't know
// it yet (no snapshot since the request) or that is soft-deleted, or a
// library item holds it (library.go). A sweep:
//
//  1. clears orphaned_at on previews that are referenced again;
//  2. marks the others orphaned;
//  3. for previews orphaned at least OrphanGrace and created at least
//     MinAge ago, flushes the boards that requested them (a long-open
//     board's refs can be old), then deletes those still unreferenced,
//     with their files.

// Flusher asks the sync sidecar to write a fresh snapshot of a board.
type Flusher interface {
	Flush(ctx context.Context, boardID string) error
}

// GCStats counts what one sweep did.
type GCStats struct{ Revived, Orphaned, Deleted int }

const unfurlReferenced = `(EXISTS (SELECT 1 FROM doc_refs r WHERE r.kind = 'unfurl' AND r.ref_id = unfurls.id)
	OR EXISTS (SELECT 1 FROM unfurl_boards ub JOIN boards b ON b.id = ub.board_id WHERE ub.unfurl_id = unfurls.id
		AND (b.deleted_at IS NOT NULL OR NOT EXISTS (SELECT 1 FROM board_docs d
			WHERE d.board_id = ub.board_id AND d.snapshot_at IS NOT NULL AND d.snapshot_at > ub.added_at)))
	OR ` + libraryRef + `)`

// Run sweeps every GCInterval until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(s.d.GCInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			st, err := s.Sweep(ctx)
			if err != nil {
				s.d.Log.ErrorContext(ctx, "unfurl gc", "err", err)
			} else if st != (GCStats{}) {
				s.d.Log.InfoContext(ctx, "unfurl gc", "revived", st.Revived, "orphaned", st.Orphaned, "deleted", st.Deleted)
			}
		}
	}
}

// Sweep runs one GC pass.
func (s *Service) Sweep(ctx context.Context) (GCStats, error) {
	var st GCStats
	now := s.d.Now()
	err := s.d.DB.Tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE unfurls SET orphaned_at = NULL WHERE orphaned_at IS NOT NULL AND `+unfurlReferenced)
		if err != nil {
			return err
		}
		st.Revived = affected(res)
		res, err = tx.ExecContext(ctx, `UPDATE unfurls SET orphaned_at = ? WHERE orphaned_at IS NULL AND NOT `+unfurlReferenced, db.Millis(now))
		if err != nil {
			return err
		}
		st.Orphaned = affected(res)
		return nil
	})
	if err != nil {
		return st, err
	}
	orphanCut, ageCut := db.Millis(now.Add(-s.d.OrphanGrace)), db.Millis(now.Add(-s.d.MinAge))
	ids, err := s.strings(ctx, `SELECT id FROM unfurls WHERE orphaned_at IS NOT NULL AND orphaned_at <= ? AND created_at <= ? LIMIT 1000`, orphanCut, ageCut)
	if err != nil {
		return st, err
	}
	flushed := map[string]error{}
	for _, id := range ids {
		boards, err := s.strings(ctx, `SELECT ub.board_id FROM unfurl_boards ub JOIN boards b ON b.id = ub.board_id WHERE ub.unfurl_id = ? AND b.deleted_at IS NULL`, id)
		if err != nil {
			return st, err
		}
		ok := true
		for _, b := range boards {
			if s.d.Flusher == nil {
				break
			}
			ferr, done := flushed[b]
			if !done {
				ferr = s.d.Flusher.Flush(ctx, b)
				flushed[b] = ferr
			}
			if ferr != nil {
				s.d.Log.WarnContext(ctx, "unfurl gc: flush failed; keeping the preview this round", "board", b, "err", ferr)
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		assets, deleted, err := s.deleteOrphan(ctx, id, orphanCut, ageCut)
		if err != nil {
			return st, err
		}
		if deleted {
			st.Deleted++
		}
		for _, a := range assets {
			if err := os.Remove(s.path(a)); err != nil && !errors.Is(err, os.ErrNotExist) {
				s.d.Log.WarnContext(ctx, "unfurl gc: remove asset", "err", err)
			}
		}
	}
	return st, nil
}

// deleteOrphan deletes preview id (its assets and requests go by cascade)
// if it is still orphaned past the cuts and unreferenced after the flush.
func (s *Service) deleteOrphan(ctx context.Context, id string, orphanCut, ageCut int64) (assets []string, deleted bool, err error) {
	err = s.d.DB.Tx(ctx, func(tx *sql.Tx) error {
		assets = nil
		if _, err := tx.ExecContext(ctx, `UPDATE unfurls SET orphaned_at = NULL WHERE id = ? AND `+unfurlReferenced, id); err != nil {
			return err
		}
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
		res, err := tx.ExecContext(ctx, `DELETE FROM unfurls WHERE id = ? AND orphaned_at IS NOT NULL AND orphaned_at <= ? AND created_at <= ? AND NOT `+unfurlReferenced,
			id, orphanCut, ageCut)
		if err != nil {
			return err
		}
		deleted = affected(res) == 1
		return nil
	})
	if !deleted {
		assets = nil
	}
	return assets, deleted, err
}

func (s *Service) strings(ctx context.Context, q string, args ...any) ([]string, error) {
	rows, err := s.d.DB.R.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func affected(r sql.Result) int {
	n, _ := r.RowsAffected()
	return int(n)
}

// boardBytes is what board holds toward LOOM_MAX_BOARD_BYTES: its media and
// the assets of every preview it shows (C3; shared previews count in full on
// each board, as media copies do).
func boardBytes(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, board string) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx, `SELECT
		COALESCE((SELECT SUM(size) FROM media WHERE board_id = ?1), 0) +
		COALESCE((SELECT SUM(a.size) FROM unfurl_assets a WHERE a.unfurl_id IN (
			SELECT ref_id FROM doc_refs WHERE board_id = ?1 AND kind = 'unfurl'
			UNION SELECT unfurl_id FROM unfurl_boards WHERE board_id = ?1)), 0)`, board).Scan(&n)
	return n, err
}
