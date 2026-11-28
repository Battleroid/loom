package media

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Battleroid/loom/internal/db"
	"github.com/Battleroid/loom/internal/ids"
)

// Media is one media row.
type Media struct {
	ID        string
	BoardID   string
	SHA       string
	Kind      string
	Mime      string
	Size      int64
	W, H      int
	Name      string
	ThumbMime string
}

// Info is the JSON the upload and copy endpoints answer with
// (docs/contracts.md, "Go HTTP surface").
type Info struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Mime  string `json:"mime"`
	Size  int64  `json:"size"`
	W     int    `json:"w"`
	H     int    `json:"h"`
	Name  string `json:"name"`
	URL   string `json:"url"`
	Thumb string `json:"thumb"`
}

// Info is the client's view of m. Every image has a thumb URL: it serves
// the thumbnail, or the original when the image is small enough to need
// none.
func (m *Media) Info() Info {
	in := Info{ID: m.ID, Kind: m.Kind, Mime: m.Mime, Size: m.Size, W: m.W, H: m.H, Name: m.Name, URL: "/m/" + m.ID}
	if m.Kind == KindImage {
		in.Thumb = "/m/" + m.ID + "/thumb"
	}
	return in
}

// errQuota means the board's media would pass LOOM_MAX_BOARD_BYTES.
var errQuota = errors.New("media: board quota exceeded")

// blobs is the content-addressed file store under files/media/.
type blobs struct{ dir string }

func (b blobs) path(sha string) string  { return filepath.Join(b.dir, sha[:2], sha) }
func (b blobs) thumb(sha string) string { return b.path(sha) + ".thumb" }
func (b blobs) tmpDir() string          { return filepath.Join(b.dir, "tmp") }

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// place moves tmp to the blob for sha, or drops tmp when the blob is
// already there. The caller holds Service.blobMu.
func (b blobs) place(tmp, sha string, thumbTmp string) (created bool, err error) {
	dst := b.path(sha)
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return false, err
	}
	if exists(dst) {
		_ = os.Remove(tmp)
	} else {
		if err := os.Rename(tmp, dst); err != nil {
			return false, err
		}
		created = true
	}
	if thumbTmp != "" {
		if exists(b.thumb(sha)) {
			_ = os.Remove(thumbTmp)
		} else if err := os.Rename(thumbTmp, b.thumb(sha)); err != nil {
			return created, err
		}
	}
	return created, nil
}

// remove deletes the blob and its thumbnail. The caller holds blobMu and
// has checked that no row has the sha.
func (b blobs) remove(sha string) error {
	err := os.Remove(b.path(sha))
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if e := os.Remove(b.thumb(sha)); e != nil && !errors.Is(e, os.ErrNotExist) {
		err = errors.Join(err, e)
	}
	return err
}

const mediaCols = `id, board_id, sha256, kind, mime, size, w, h, name, thumb_mime`

type scanner interface{ Scan(...any) error }

func scanMedia(r scanner) (*Media, error) {
	m := &Media{}
	if err := r.Scan(&m.ID, &m.BoardID, &m.SHA, &m.Kind, &m.Mime, &m.Size, &m.W, &m.H, &m.Name, &m.ThumbMime); err != nil {
		return nil, err
	}
	return m, nil
}

// get reads one row, or nil when there is none.
func (s *Service) get(ctx context.Context, id string) (*Media, error) {
	if !ids.Valid(id) {
		return nil, nil
	}
	m, err := scanMedia(s.d.DB.R.QueryRowContext(ctx, `SELECT `+mediaCols+` FROM media WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return m, err
}

// bySHA returns any row with this sha (to reuse its probe and thumbnail), or nil.
func (s *Service) bySHA(ctx context.Context, sha string) (*Media, error) {
	m, err := scanMedia(s.d.DB.R.QueryRowContext(ctx, `SELECT `+mediaCols+` FROM media WHERE sha256 = ? LIMIT 1`, sha))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return m, err
}

// used is what a board holds toward LOOM_MAX_BOARD_BYTES: its media (copies
// count in full) and the re-hosted assets of the link previews it shows
// (C3; the unfurl service counts the same way).
func used(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, boardID string) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx, `SELECT
		COALESCE((SELECT SUM(size) FROM media WHERE board_id = ?1), 0) +
		COALESCE((SELECT SUM(a.size) FROM unfurl_assets a WHERE a.unfurl_id IN (
			SELECT ref_id FROM doc_refs WHERE board_id = ?1 AND kind = 'unfurl'
			UNION SELECT unfurl_id FROM unfurl_boards WHERE board_id = ?1)), 0)`, boardID).Scan(&n)
	return n, err
}

// insert adds m (with a fresh id) to its board, inside the quota. The caller
// holds blobMu and has made sure the blob exists.
func (s *Service) insert(ctx context.Context, m *Media, userID string) error {
	m.ID = ids.New()
	var by any
	if userID != "" {
		by = userID
	}
	return s.d.DB.Tx(ctx, func(tx *sql.Tx) error {
		n, err := used(ctx, tx, m.BoardID)
		if err != nil {
			return err
		}
		if n+m.Size > s.d.MaxBoardBytes {
			return errQuota
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO media (`+mediaCols+`, created_by, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			m.ID, m.BoardID, m.SHA, m.Kind, m.Mime, m.Size, m.W, m.H, m.Name, m.ThumbMime, by, db.Millis(s.now()))
		if err != nil {
			return fmt.Errorf("media: insert: %w", err)
		}
		return nil
	})
}

// shaInUse reports whether any row still has sha: a board's media, or a
// library item's file (library_media, internal/library).
func (s *Service) shaInUse(ctx context.Context, sha string) (bool, error) {
	var ok bool
	err := s.d.DB.W.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM media WHERE sha256 = ?1)
		OR EXISTS (SELECT 1 FROM library_media WHERE sha256 = ?1)`, sha).Scan(&ok)
	return ok, err
}
