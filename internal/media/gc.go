package media

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"time"

	"github.com/Battleroid/loom/internal/db"
)

// GC. The sidecar replaces a board's doc_refs with every snapshot, so they
// say which media the board's document uses. A sweep:
//
//  1. clears orphaned_at on rows that are referenced again (an undo, a
//     paste of the node back);
//  2. marks rows orphaned that a snapshot taken after their upload does not
//     reference (before that snapshot, doc_refs simply cannot know them);
//  3. for rows orphaned at least OrphanGrace and created at least MinAge
//     ago, asks the sidecar to flush the board (a long-open board's doc_refs
//     can be old) and then deletes those still unreferenced;
//  4. unlinks a blob once no row has its sha, and drops stale temp files.
//
// Media on soft-deleted boards is left alone: the board may come back. Once
// the board has been deleted for LOOM_DELETED_BOARD_RETENTION, the purge
// (internal/purge) removes it with PurgeBoard.

// SweepStats counts what one sweep did.
type SweepStats struct {
	Revived, Orphaned, Deleted, Blobs int
}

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
				s.d.Log.ErrorContext(ctx, "media gc", "err", err)
			} else if st != (SweepStats{}) {
				s.d.Log.InfoContext(ctx, "media gc", "revived", st.Revived, "orphaned", st.Orphaned, "deleted", st.Deleted, "blobs", st.Blobs)
			}
		}
	}
}

const referenced = `EXISTS (SELECT 1 FROM doc_refs r WHERE r.board_id = media.board_id AND r.kind = 'media' AND r.ref_id = media.id)`

// Sweep runs one GC pass.
func (s *Service) Sweep(ctx context.Context) (SweepStats, error) {
	var st SweepStats
	now := s.now()
	err := s.d.DB.Tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE media SET orphaned_at = NULL WHERE orphaned_at IS NOT NULL AND `+referenced)
		if err != nil {
			return err
		}
		st.Revived = rowsAffected(res)
		res, err = tx.ExecContext(ctx, `UPDATE media SET orphaned_at = ? WHERE orphaned_at IS NULL AND NOT `+referenced+`
			AND EXISTS (SELECT 1 FROM board_docs d JOIN boards b ON b.id = d.board_id
				WHERE d.board_id = media.board_id AND b.deleted_at IS NULL AND d.snapshot_at IS NOT NULL AND d.snapshot_at > media.created_at)`,
			db.Millis(now))
		if err != nil {
			return err
		}
		st.Orphaned = rowsAffected(res)
		return nil
	})
	if err != nil {
		return st, err
	}

	orphanCut, ageCut := db.Millis(now.Add(-s.d.OrphanGrace)), db.Millis(now.Add(-s.d.MinAge))
	rows, err := s.d.DB.R.QueryContext(ctx, `SELECT DISTINCT board_id FROM media WHERE orphaned_at IS NOT NULL AND orphaned_at <= ? AND created_at <= ?`, orphanCut, ageCut)
	if err != nil {
		return st, err
	}
	var boards []string
	for rows.Next() {
		var b string
		if err := rows.Scan(&b); err != nil {
			_ = rows.Close()
			return st, err
		}
		boards = append(boards, b)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return st, err
	}
	for _, b := range boards {
		if s.d.Flusher != nil {
			if err := s.d.Flusher.Flush(ctx, b); err != nil {
				s.d.Log.WarnContext(ctx, "media gc: flush failed; keeping the board's media this round", "board", b, "err", err)
				continue
			}
		}
		n, blobsGone, err := s.deleteOrphans(ctx, b, orphanCut, ageCut)
		if err != nil {
			return st, err
		}
		st.Deleted += n
		st.Blobs += blobsGone
	}
	s.cleanTemp(time.Now()) // file times are real, whatever the clock says
	return st, nil
}

// deleteOrphans deletes one board's expired, still unreferenced rows and
// the blobs no row needs any more.
func (s *Service) deleteOrphans(ctx context.Context, boardID string, orphanCut, ageCut int64) (deleted, blobsGone int, err error) {
	s.blobMu.Lock()
	defer s.blobMu.Unlock()
	var shas []string
	err = s.d.DB.Tx(ctx, func(tx *sql.Tx) error {
		// The flush may just have put some back into doc_refs.
		if _, err := tx.ExecContext(ctx, `UPDATE media SET orphaned_at = NULL WHERE board_id = ? AND orphaned_at IS NOT NULL AND `+referenced, boardID); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `DELETE FROM media WHERE board_id = ? AND orphaned_at IS NOT NULL AND orphaned_at <= ? AND created_at <= ?
			AND NOT `+referenced+` RETURNING sha256`, boardID, orphanCut, ageCut)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var sha string
			if err := rows.Scan(&sha); err != nil {
				return err
			}
			shas = append(shas, sha)
		}
		return rows.Err()
	})
	if err != nil {
		return 0, 0, err
	}
	seen := map[string]bool{}
	for _, sha := range shas {
		if seen[sha] {
			continue
		}
		seen[sha] = true
		inUse, err := s.shaInUse(ctx, sha)
		if err != nil {
			return len(shas), blobsGone, err
		}
		if inUse {
			continue
		}
		if err := s.blobs.remove(sha); err != nil {
			s.d.Log.WarnContext(ctx, "media gc: remove blob", "err", err)
			continue
		}
		blobsGone++
	}
	return len(shas), blobsGone, nil
}

// cleanTemp drops upload temp files a crash left behind.
func (s *Service) cleanTemp(now time.Time) {
	ents, err := os.ReadDir(s.blobs.tmpDir())
	if err != nil {
		return
	}
	for _, e := range ents {
		info, err := e.Info()
		if err == nil && now.Sub(info.ModTime()) > 24*time.Hour {
			_ = os.Remove(filepath.Join(s.blobs.tmpDir(), e.Name()))
		}
	}
}

func rowsAffected(r sql.Result) int {
	n, _ := r.RowsAffected()
	return int(n)
}

// PurgeBoard deletes a soft-deleted board for good (the share purge, after
// LOOM_DELETED_BOARD_RETENTION): the boards row goes, and with it, by
// cascade, its doc, updates, doc_refs, share links, members, unfurl
// requests and media rows. Then every blob no other row uses is unlinked.
// It runs under blobMu, so an upload of the same bytes elsewhere can't
// lose its blob. A board that is not deleted (or is gone already) is left
// alone: purged reports whether anything happened.
func (s *Service) PurgeBoard(ctx context.Context, boardID string) (purged bool, rows, blobsGone int, err error) {
	s.blobMu.Lock()
	defer s.blobMu.Unlock()
	var shas []string
	err = s.d.DB.Tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.QueryContext(ctx, `SELECT sha256 FROM media WHERE board_id = ?`, boardID)
		if err != nil {
			return err
		}
		for res.Next() {
			var sha string
			if err := res.Scan(&sha); err != nil {
				_ = res.Close()
				return err
			}
			shas = append(shas, sha)
		}
		_ = res.Close()
		if err := res.Err(); err != nil {
			return err
		}
		del, err := tx.ExecContext(ctx, `DELETE FROM boards WHERE id = ? AND deleted_at IS NOT NULL`, boardID)
		if err != nil {
			return err
		}
		purged = rowsAffected(del) == 1
		return nil
	})
	if err != nil || !purged {
		return false, 0, 0, err
	}
	seen := map[string]bool{}
	for _, sha := range shas {
		if seen[sha] {
			continue
		}
		seen[sha] = true
		inUse, err := s.shaInUse(ctx, sha)
		if err != nil {
			return true, len(shas), blobsGone, err
		}
		if inUse {
			continue
		}
		if err := s.blobs.remove(sha); err != nil {
			s.d.Log.WarnContext(ctx, "board purge: remove blob", "err", err)
			continue
		}
		blobsGone++
	}
	return true, len(shas), blobsGone, nil
}
