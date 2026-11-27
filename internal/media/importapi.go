package media

// The import API (M6, internal/exportimport). An imported file goes through
// the same steps as an upload: it is streamed to a temp file while hashed,
// classified from its first bytes, probed and thumbnailed (Stage). Then
// Adopt runs the importer's one transaction, which inserts the rows with
// InsertTx, and places the blobs afterwards, all under blobMu so GC can't
// unlink a blob an imported row is about to share.

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/Battleroid/loom/internal/db"
)

// Staged is a file prepared for import: hashed, classified and (images)
// probed and thumbnailed exactly as an upload would be.
type Staged struct {
	SHA       string
	Kind      string
	Mime      string
	Size      int64
	W, H      int
	Name      string // cleaned
	ThumbMime string

	tmp, thumbTmp string
	placed        bool // Adopt moved the blob into the store
	created       bool // and the store did not have it before
}

// ErrStageTooLarge means the file passed the max given to Stage.
var ErrStageTooLarge = errors.New("media: file too large")

// ErrStageEmpty means the file has no bytes (media rows need at least one).
var ErrStageEmpty = errors.New("media: file is empty")

// Stage streams r (at most max bytes) to a temp file in the blob store's
// temp folder and classifies it like an upload. The caller must Discard it
// unless Adopt placed it.
func (s *Service) Stage(ctx context.Context, r io.Reader, name string, max int64) (*Staged, error) {
	if err := os.MkdirAll(s.blobs.tmpDir(), 0o750); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(s.blobs.tmpDir(), "imp-*")
	if err != nil {
		return nil, err
	}
	st := &Staged{tmp: f.Name(), Name: cleanName(name)}
	h := sha256.New()
	head := &headWriter{max: sniffLen}
	size, err := io.Copy(io.MultiWriter(f, h, head), io.LimitReader(r, max+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	switch {
	case err != nil:
		st.Discard()
		return nil, err
	case size > max:
		st.Discard()
		return nil, ErrStageTooLarge
	case size == 0:
		st.Discard()
		return nil, ErrStageEmpty
	}
	st.SHA, st.Size = hex.EncodeToString(h.Sum(nil)), size
	st.Kind, st.Mime = classify(head.b, st.Name)
	if st.Kind != KindImage {
		return st, nil
	}
	if prev, err := s.bySHA(ctx, st.SHA); err != nil {
		st.Discard()
		return nil, err
	} else if prev != nil && (prev.ThumbMime == "" || exists(s.blobs.thumb(st.SHA))) {
		st.Kind, st.Mime, st.W, st.H, st.ThumbMime = prev.Kind, prev.Mime, prev.W, prev.H, prev.ThumbMime
		return st, nil
	}
	info, err := probeImage(st.tmp, st.Mime)
	if err != nil {
		st.Kind, st.Mime = KindFile, "application/octet-stream"
		return st, nil
	}
	st.W, st.H = info.W, info.H
	if needsThumb(info) {
		s.thumbs <- struct{}{}
		st.thumbTmp = st.tmp + ".thumb"
		st.ThumbMime, err = makeThumb(st.tmp, st.Mime, info, st.thumbTmp)
		<-s.thumbs
		if err != nil {
			s.d.Log.WarnContext(ctx, "media: thumbnail", "err", err)
			st.ThumbMime = ""
			_ = os.Remove(st.thumbTmp)
			st.thumbTmp = ""
		}
	}
	return st, nil
}

// Discard removes the staged temp files (a no-op once placed).
func (st *Staged) Discard() {
	if st == nil || st.placed {
		return
	}
	_ = os.Remove(st.tmp)
	if st.thumbTmp != "" {
		_ = os.Remove(st.thumbTmp)
	}
}

// InsertTx inserts a media row for st inside the caller's transaction (no
// quota check: the importer checks the board's total itself).
func InsertTx(ctx context.Context, tx *sql.Tx, id, boardID string, st *Staged, userID string, now time.Time) error {
	var by any
	if userID != "" {
		by = userID
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO media (`+mediaCols+`, created_by, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, boardID, st.SHA, st.Kind, st.Mime, st.Size, st.W, st.H, st.Name, st.ThumbMime, by, db.Millis(now))
	if err != nil {
		return fmt.Errorf("media: insert: %w", err)
	}
	return nil
}

// Adopt runs commit (the importer's transaction, which inserts the rows
// for staged with InsertTx) and then places every staged blob, holding the
// blob lock throughout. If commit fails nothing is placed. If placing fails
// after commit, the error is returned; the caller deletes its rows and
// then calls Unplace.
func (s *Service) Adopt(staged []*Staged, commit func() error) error {
	s.blobMu.Lock()
	defer s.blobMu.Unlock()
	if err := commit(); err != nil {
		return err
	}
	for _, st := range staged {
		created, err := s.blobs.place(st.tmp, st.SHA, st.thumbTmp)
		st.created = created // even on a thumbnail error, so Unplace can remove the blob
		if err != nil {
			return err
		}
		st.placed, st.created = true, created
	}
	return nil
}

// Unplace removes the blobs Adopt created that no row uses any more: the
// importer calls it after deleting its rows when a later step failed.
func (s *Service) Unplace(staged []*Staged) {
	s.blobMu.Lock()
	defer s.blobMu.Unlock()
	s.unplaceLocked(staged)
}

func (s *Service) unplaceLocked(staged []*Staged) {
	for _, st := range staged {
		if !st.created {
			continue
		}
		if used, err := s.shaInUse(context.Background(), st.SHA); err == nil && !used {
			_ = s.blobs.remove(st.SHA)
		}
		st.created = false
	}
}

// BlobPath is where the bytes of a media row with this sha live (export).
func (s *Service) BlobPath(sha string) string { return s.blobs.path(sha) }
