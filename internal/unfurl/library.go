package unfurl

// The library API (internal/library). A library link item owns a private
// preview: a row with imported = 1 and url_key "lib:<id>", which no lookup
// by URL finds and no refresh changes, so the saved post survives its
// original being edited or deleted. library_items.unfurl_id counts as a
// reference in the GC (gc.go) and the purge's Collect (store.go), and the
// item's owner may load the preview and its assets (canView).
//
// Placing the item on a board records an unfurl_boards row for the private
// preview (ShowOnBoard), the same as an editor's POST /api/unfurl: the
// board then shares it under the usual reference rules, and its bytes count
// toward that board's LOOM_MAX_BOARD_BYTES.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Battleroid/loom/internal/ids"
)

// LibraryKey is the url_key of a library item's private preview.
func LibraryKey(id string) string { return "lib:" + id }

// ErrNoRoom means a preview's assets would not fit the space left (a
// library's or a board's quota).
var ErrNoRoom = errors.New("unfurl: no room for the preview's assets")

// libraryRef is the reference a library item holds on a preview.
const libraryRef = `EXISTS (SELECT 1 FROM library_items li WHERE li.unfurl_id = unfurls.id)`

// FetchPrivate fetches t now, through the same fetcher (netguard, or the
// fixtures in tests) and caps as a board unfurl, into a new private
// preview. Its new assets take at most budget bytes together; those that
// don't fit are left out, as for a full board. A failed fetch still makes a
// plain card from the URL. ErrLimited past the per-user rate.
func (s *Service) FetchPrivate(ctx context.Context, t Target, userID string, budget int64) (*Row, error) {
	if ok, _ := s.d.Limit.Allow("unfurl:" + userID); !ok {
		return nil, ErrLimited
	}
	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), unfurlBudget)
	defer cancel()
	select {
	case s.sem <- struct{}{}:
		defer func() { <-s.sem }()
	case <-fctx.Done():
		return nil, fctx.Err()
	}
	d := s.fetcher.Fetch(fctx, t)
	now := s.d.Now()
	row := &Row{ID: ids.New(), Status: StatusOK, FetchedAt: now, ExpiresAt: now.Add(TTL)}
	if !d.OK {
		row.Status = StatusFailed
		s.d.Log.InfoContext(ctx, "library unfurl failed; storing a plain card", "provider", t.Provider, "trace", strings.Join(d.Trace, "; "))
	}
	row.Key = LibraryKey(row.ID)
	data, keep := s.host(fctx, row.ID, d, nil, max(0, min(budget, int64(maxAssetTotal)+s.d.Cfg.MaxUnfurlVideo)))
	data.ID = row.ID
	row.Data = data
	if err := s.savePrivate(ctx, row, t.URL, t.Provider, userID, keep); err != nil {
		for _, a := range keep {
			_ = os.Remove(s.path(a.ID))
		}
		return nil, err
	}
	return row, nil
}

// ClonePrivate copies preview srcID (one a board shows, when a link node is
// saved to the library) into a new private preview with its own copies of
// the files. ErrNoRoom when its assets pass budget; nil, nil when srcID is
// gone.
func (s *Service) ClonePrivate(ctx context.Context, srcID, userID string, budget int64) (*Row, error) {
	src, err := s.store.ByID(ctx, srcID)
	if err != nil || src == nil {
		return nil, err
	}
	var url, provider string
	if err := s.d.DB.R.QueryRowContext(ctx, `SELECT url, provider FROM unfurls WHERE id = ?`, srcID).Scan(&url, &provider); err != nil {
		return nil, err
	}
	old, err := s.store.Assets(ctx, srcID)
	if err != nil {
		return nil, err
	}
	var total int64
	for _, a := range old {
		total += a.Size
	}
	if total > budget {
		return nil, ErrNoRoom
	}
	now := s.d.Now()
	row := &Row{ID: ids.New(), Status: src.Status, FetchedAt: now, ExpiresAt: now.Add(TTL), Data: src.Data}
	row.Key = LibraryKey(row.ID)
	moved := map[string]string{}
	var keep []Asset
	fail := func(err error) (*Row, error) {
		for _, a := range keep {
			_ = os.Remove(s.path(a.ID))
		}
		return nil, err
	}
	for _, a := range old {
		n := a
		n.ID, n.UnfurlID = ids.New(), row.ID
		if err := s.copyFile(s.path(a.ID), s.path(n.ID)); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue // a file that is gone is a picture the card no longer has
			}
			return fail(err)
		}
		moved[AssetURL(a.ID)] = AssetURL(n.ID)
		keep = append(keep, n)
	}
	re := func(u string) string { return moved[u] }
	d := row.Data
	d.ID = row.ID
	d.Media = make([]Media, 0, len(src.Data.Media))
	for _, m := range src.Data.Media {
		m.URL, m.Poster = re(m.URL), re(m.Poster)
		if m.URL == "" && m.Poster == "" {
			continue
		}
		d.Media = append(d.Media, m)
	}
	d.Thumb, d.Icon = re(d.Thumb), re(d.Icon)
	row.Data = d
	if err := s.savePrivate(ctx, row, url, provider, userID, keep); err != nil {
		return fail(err)
	}
	return row, nil
}

// copyFile makes dst a copy of src: a hard link when the file system allows,
// else a byte copy.
func (s *Service) copyFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return err
	}
	if err := os.Link(src, dst); err == nil {
		return nil
	} else if errors.Is(err, os.ErrNotExist) {
		return err
	}
	in, err := os.Open(src) // #nosec G304 -- a path built from an asset id we stored
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".tmp-*")
	if err != nil {
		return err
	}
	_, werr := io.Copy(tmp, in)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), dst); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return nil
}

// savePrivate inserts a private preview and its assets.
func (s *Service) savePrivate(ctx context.Context, r *Row, url, provider, by string, keep []Asset) error {
	js, err := json.Marshal(r.Data)
	if err != nil {
		return err
	}
	now := s.d.Now().UnixMilli()
	return s.d.DB.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO unfurls (id, url_key, url, provider, json, status, fetched_at, expires_at, created_at, created_by, imported)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1)`,
			r.ID, r.Key, url, provider, string(js), r.Status, r.FetchedAt.UnixMilli(), r.ExpiresAt.UnixMilli(), now, by); err != nil {
			return err
		}
		for _, a := range keep {
			if _, err := tx.ExecContext(ctx, `INSERT INTO unfurl_assets (id, unfurl_id, kind, mime, size, w, h, sha256, source_url, created_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, a.ID, r.ID, a.Kind, a.Mime, a.Size, a.W, a.H, a.SHA256, a.Source, now); err != nil {
				return err
			}
		}
		return nil
	})
}

// AssetBytes is what preview id's files take.
func (s *Service) AssetBytes(ctx context.Context, id string) (int64, error) {
	var n int64
	err := s.d.DB.R.QueryRowContext(ctx, `SELECT COALESCE(SUM(size), 0) FROM unfurl_assets WHERE unfurl_id = ?`, id).Scan(&n)
	return n, err
}

// ShowOnBoard records that board shows preview id (a library item placed
// on it), like an editor's POST /api/unfurl. A board that does not show it
// yet must have room for its assets (ErrNoRoom).
func (s *Service) ShowOnBoard(ctx context.Context, id, board, userID string) error {
	shows, err := s.store.BoardShows(ctx, id, board)
	if err != nil {
		return err
	}
	if !shows && s.d.Cfg.MaxBoardBytes > 0 {
		used, err := boardBytes(ctx, s.d.DB.R, board)
		if err != nil {
			return err
		}
		n, err := s.AssetBytes(ctx, id)
		if err != nil {
			return err
		}
		if used+n > s.d.Cfg.MaxBoardBytes {
			return ErrNoRoom
		}
	}
	if err := s.store.AddBoard(ctx, id, board, userID, s.d.Now()); errors.Is(err, errRaced) {
		return ErrGone
	} else if err != nil {
		return err
	}
	return nil
}

// ErrGone means the preview no longer exists.
var ErrGone = errors.New("unfurl: preview gone")

// libraryOwns reports whether userID has a library item holding preview id.
func (s *Service) libraryOwns(ctx context.Context, userID, id string) (bool, error) {
	var ok bool
	err := s.d.DB.R.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM library_items WHERE user_id = ? AND unfurl_id = ?)`, userID, id).Scan(&ok)
	return ok, err
}
