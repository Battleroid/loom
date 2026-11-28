package media

// The library API (internal/library). A library item that holds a file
// keeps a library_media row with the blob's sha; shaInUse counts those rows
// as users of the blob, so GC and the board purge leave it alone while an
// item holds it. Every step that makes or drops a reference to a blob runs
// under blobMu, like uploads and GC.

import (
	"context"
	"errors"
	"net/http"
)

// ErrBoardFull means placing the media would pass the board's
// LOOM_MAX_BOARD_BYTES.
var ErrBoardFull = errQuota

// ErrBlobMissing means the stored bytes for a sha are gone.
var ErrBlobMissing = errors.New("media: blob missing")

// Lookup returns the media row id, or nil when there is none.
func (s *Service) Lookup(ctx context.Context, id string) (*Media, error) { return s.get(ctx, id) }

// Retain runs insert, which adds a row (outside the media table) that uses
// sha's blob, under the blob lock and only while the blob exists.
func (s *Service) Retain(sha string, insert func() error) error {
	s.blobMu.Lock()
	defer s.blobMu.Unlock()
	if len(sha) != 64 || !exists(s.blobs.path(sha)) {
		return ErrBlobMissing
	}
	return insert()
}

// Release runs del, which deletes rows that used blobs and returns their
// shas, and then unlinks every blob no row uses any more, all under the
// blob lock.
func (s *Service) Release(ctx context.Context, del func() ([]string, error)) error {
	s.blobMu.Lock()
	defer s.blobMu.Unlock()
	shas, err := del()
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, sha := range shas {
		if seen[sha] || len(sha) != 64 {
			continue
		}
		seen[sha] = true
		used, err := s.shaInUse(ctx, sha)
		if err != nil {
			return err
		}
		if !used {
			if err := s.blobs.remove(sha); err != nil {
				s.d.Log.WarnContext(ctx, "media: release blob", "err", err)
			}
		}
	}
	return nil
}

// CopyToBoard adds a media row for m's blob on boardID (placing a library
// item), inside the board's quota (ErrBoardFull). m's own ID and BoardID
// are ignored.
func (s *Service) CopyToBoard(ctx context.Context, m Media, boardID, userID string) (Info, error) {
	m.BoardID = boardID
	s.blobMu.Lock()
	defer s.blobMu.Unlock()
	if len(m.SHA) != 64 || !exists(s.blobs.path(m.SHA)) {
		return Info{}, ErrBlobMissing
	}
	if err := s.insert(ctx, &m, userID); err != nil {
		return Info{}, err
	}
	return m.Info(), nil
}

// Serve sends m's bytes (thumb: its thumbnail, by the /m/{id}/thumb rules)
// with the raw-content headers. The caller has checked access.
func (s *Service) Serve(w http.ResponseWriter, r *http.Request, m *Media, thumb bool) {
	if thumb {
		s.sendThumb(w, r, m)
		return
	}
	s.serveFile(w, r, s.blobs.path(m.SHA), m.Mime, `"`+m.SHA+`"`, m.Name, m.Kind != KindFile)
}
