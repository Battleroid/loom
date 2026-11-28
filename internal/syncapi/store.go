// Package syncapi is the Go side of the internal API the sync sidecar calls
// to load and persist Yjs documents (docs/contracts.md, "Internal API: Go").
// It is served on its own listener (LOOM_INTERNAL_LISTEN), never on the
// public router, and authenticates every call with the internal bearer.
package syncapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Battleroid/loom/internal/db"
)

// Errors the handlers map to status codes.
var (
	ErrNotFound = errors.New("syncapi: board not found")
	ErrStale    = errors.New("syncapi: snapshot is older than the stored one")
)

// Store reads and writes board_docs, board_doc_updates and doc_refs.
type Store struct {
	db  *db.DB
	now func() time.Time
}

// NewStore returns a store on d.
func NewStore(d *db.DB) *Store { return &Store{db: d, now: time.Now} }

// Update is one stored Yjs update.
type Update struct {
	Seq  int64
	Data []byte
}

// Doc is what the sidecar loads: the snapshot (nil before the first one)
// and the updates after it, in seq order.
type Doc struct {
	Snapshot    []byte
	SnapshotSeq int64
	Updates     []Update
}

// Refs are the media and unfurl ids a snapshot references.
type Refs struct {
	Media   []string `json:"media"`
	Unfurls []string `json:"unfurls"`
}

// UnmarshalJSON decodes refs tolerantly: the ids come from document
// content an editor controls, so a value that is not a non-empty string
// (or a refs value that is not an object, or a list that is not an array)
// is skipped rather than failing the whole snapshot.
func (r *Refs) UnmarshalJSON(b []byte) error {
	var raw map[string]json.RawMessage
	*r = Refs{}
	if json.Unmarshal(b, &raw) != nil {
		return nil
	}
	r.Media = stringIDs(raw["media"])
	r.Unfurls = stringIDs(raw["unfurls"])
	return nil
}

func stringIDs(b json.RawMessage) []string {
	var items []json.RawMessage
	if len(b) == 0 || json.Unmarshal(b, &items) != nil {
		return nil
	}
	var out []string
	for _, it := range items {
		var s string
		if json.Unmarshal(it, &s) == nil && s != "" {
			out = append(out, s)
		}
	}
	return out
}

// Snapshot is one compaction from the sidecar.
type Snapshot struct {
	CoversSeq  int64
	State      []byte
	Projection json.RawMessage // a docschema Projection object
	Refs       Refs
}

type queryer interface {
	QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row
}

func liveBoard(ctx context.Context, q queryer, boardID string) error {
	var ok bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM boards WHERE id = ? AND deleted_at IS NULL)`, boardID).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}
	return nil
}

// ensureDocTx makes sure the board has a board_docs row (boards get one
// when they are created; this covers boards made by other means).
func (s *Store) ensureDocTx(ctx context.Context, tx *sql.Tx, boardID string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO board_docs (board_id, updated_at) VALUES (?, ?) ON CONFLICT (board_id) DO NOTHING`,
		boardID, db.Millis(s.now()))
	return err
}

// Load returns the board's document, read in one consistent snapshot.
func (s *Store) Load(ctx context.Context, boardID string) (*Doc, error) {
	tx, err := s.db.R.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := liveBoard(ctx, tx, boardID); err != nil {
		return nil, err
	}
	d := &Doc{}
	err = tx.QueryRowContext(ctx, `SELECT snapshot, snapshot_seq FROM board_docs WHERE board_id = ?`, boardID).Scan(&d.Snapshot, &d.SnapshotSeq)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT seq, data FROM board_doc_updates WHERE board_id = ? AND seq > ? ORDER BY seq`, boardID, d.SnapshotSeq)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var u Update
		if err := rows.Scan(&u.Seq, &u.Data); err != nil {
			return nil, err
		}
		d.Updates = append(d.Updates, u)
	}
	return d, rows.Err()
}

// Append stores updates in order and returns their seqs. Seqs come from
// board_docs.last_seq, so they keep increasing after a snapshot has pruned
// the rows before it.
func (s *Store) Append(ctx context.Context, boardID string, updates [][]byte) ([]int64, error) {
	seqs := make([]int64, 0, len(updates))
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		if err := liveBoard(ctx, tx, boardID); err != nil {
			return err
		}
		if err := s.ensureDocTx(ctx, tx, boardID); err != nil {
			return err
		}
		var last int64
		if err := tx.QueryRowContext(ctx, `SELECT last_seq FROM board_docs WHERE board_id = ?`, boardID).Scan(&last); err != nil {
			return err
		}
		if len(updates) == 0 {
			return nil
		}
		now := db.Millis(s.now())
		stmt, err := tx.PrepareContext(ctx, `INSERT INTO board_doc_updates (board_id, seq, data, created_at) VALUES (?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer func() { _ = stmt.Close() }()
		for _, u := range updates {
			last++
			if _, err := stmt.ExecContext(ctx, boardID, last, u, now); err != nil {
				return err
			}
			seqs = append(seqs, last)
		}
		_, err = tx.ExecContext(ctx, `UPDATE board_docs SET last_seq = ?, updated_at = ? WHERE board_id = ?`, last, now, boardID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return seqs, nil
}

// PutSnapshot stores a snapshot in one transaction: the state, snapshot_seq
// = CoversSeq and the projection; it deletes the updates it covers and
// replaces the board's doc_refs. A CoversSeq below the stored snapshot_seq
// is ErrStale (fencing: an older compaction never overwrites a newer one);
// an equal one replaces it.
func (s *Store) PutSnapshot(ctx context.Context, boardID string, snap Snapshot) error {
	if snap.CoversSeq < 0 {
		return fmt.Errorf("syncapi: negative coversSeq")
	}
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		if err := liveBoard(ctx, tx, boardID); err != nil {
			return err
		}
		if err := s.ensureDocTx(ctx, tx, boardID); err != nil {
			return err
		}
		var stored, last int64
		if err := tx.QueryRowContext(ctx, `SELECT snapshot_seq, last_seq FROM board_docs WHERE board_id = ?`, boardID).Scan(&stored, &last); err != nil {
			return err
		}
		if snap.CoversSeq < stored {
			return ErrStale
		}
		// A snapshot can't cover updates that were never stored; if one
		// claims to, the counter moves past it so later seqs stay above
		// snapshot_seq (and are not skipped on load).
		last = max(last, snap.CoversSeq)
		now := db.Millis(s.now())
		if _, err := tx.ExecContext(ctx, `UPDATE board_docs SET snapshot = ?, snapshot_seq = ?, last_seq = ?, projection_json = ?,
			snapshot_at = ?, updated_at = ? WHERE board_id = ?`,
			snap.State, snap.CoversSeq, last, string(snap.Projection), now, now, boardID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM board_doc_updates WHERE board_id = ? AND seq <= ?`, boardID, snap.CoversSeq); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM doc_refs WHERE board_id = ?`, boardID); err != nil {
			return err
		}
		ins, err := tx.PrepareContext(ctx, `INSERT INTO doc_refs (board_id, kind, ref_id) VALUES (?, ?, ?) ON CONFLICT DO NOTHING`)
		if err != nil {
			return err
		}
		defer func() { _ = ins.Close() }()
		for kind, list := range map[string][]string{"media": snap.Refs.Media, "unfurl": snap.Refs.Unfurls} {
			for _, id := range list {
				if id == "" {
					continue
				}
				if _, err := ins.ExecContext(ctx, boardID, kind, id); err != nil {
					return err
				}
			}
		}
		return nil
	})
}
