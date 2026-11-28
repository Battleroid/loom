package boards

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"strconv"
	"time"

	"golang.org/x/image/draw"

	"github.com/Battleroid/loom/internal/access"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/db"
	"github.com/Battleroid/loom/internal/media"
	"github.com/Battleroid/loom/internal/web"
)

// Board previews: the cover of each board's card on the projects page
// (docs/contracts.md, "Board previews"). An editor's canvas draws the whole
// board into a PreviewW x PreviewH image and PUTs it; the server sniffs it,
// decodes it under media's caps, fits it to that size and stores its own
// JPEG. The upload itself is never kept or served.
const (
	PreviewW = 640
	PreviewH = 400
	// MaxPreview is the most a preview upload may be. A 640x400 JPEG is
	// 20-80 KB; this leaves room for a PNG.
	MaxPreview = 512 << 10
	// The largest upload dimensions taken (twice the stored size).
	maxPreviewSide = 2 * PreviewW
)

// Preview uploads per user and board: each costs a decode. The canvas sends
// at most one every few seconds while someone edits, plus one on leaving.
const (
	PreviewsPerMinute = 20
	PreviewBurst      = 10
)

var (
	errPreviewType   = errors.New("boards: preview is not a PNG, JPEG or WebP image")
	errPreviewSize   = errors.New("boards: preview dimensions out of range")
	errPreviewDecode = errors.New("boards: preview could not be read")
)

// processPreview turns an upload into the stored JPEG and its hash.
func processPreview(ctx context.Context, data []byte) ([]byte, string, error) {
	mime := media.SniffImage(data)
	if mime != "image/png" && mime != "image/jpeg" && mime != "image/webp" {
		return nil, "", errPreviewType
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, "", errPreviewDecode
	}
	if cfg.Width < 16 || cfg.Height < 10 || cfg.Width > maxPreviewSide || cfg.Height > maxPreviewSide {
		return nil, "", errPreviewSize
	}
	src, err := media.DecodeCapped(ctx, data, mime)
	if err != nil {
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		return nil, "", errPreviewDecode
	}
	dst := image.NewRGBA(image.Rect(0, 0, PreviewW, PreviewH))
	// Opaque ground for any transparency in a PNG or WebP.
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, coverRect(src.Bounds(), PreviewW, PreviewH), draw.Over, nil)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 84}); err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(buf.Bytes())
	return buf.Bytes(), hex.EncodeToString(sum[:8]), nil
}

// coverRect is the central part of b with the aspect w:h.
func coverRect(b image.Rectangle, w, h int) image.Rectangle {
	bw, bh := b.Dx(), b.Dy()
	if bw*h > bh*w { // wider: crop the sides
		cw := bh * w / h
		x0 := b.Min.X + (bw-cw)/2
		return image.Rect(x0, b.Min.Y, x0+cw, b.Max.Y)
	}
	ch := bw * h / w
	y0 := b.Min.Y + (bh-ch)/2
	return image.Rect(b.Min.X, y0, b.Max.X, y0+ch)
}

// PreviewStale reports whether the board's stored preview is missing or
// older than its doc (board_docs.last_seq moved past the preview's doc_seq).
func (s *Store) PreviewStale(ctx context.Context, boardID string) (bool, error) {
	var stale bool
	err := s.db.R.QueryRowContext(ctx, `SELECT coalesce((SELECT bp.doc_seq < coalesce((SELECT d.last_seq FROM board_docs d WHERE d.board_id = bp.board_id), 0)
		FROM board_previews bp WHERE bp.board_id = ?), 1)`, boardID).Scan(&stale)
	return stale, err
}

// setPreview stores a preview, stamped with the doc's current last_seq.
func (s *Store) setPreview(ctx context.Context, boardID string, img []byte, hash string, items int) error {
	now := db.Millis(s.now())
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO board_previews (board_id, hash, img, doc_seq, items, updated_at)
			SELECT b.id, ?, ?, coalesce((SELECT d.last_seq FROM board_docs d WHERE d.board_id = b.id), 0), ?, ?
			FROM boards b WHERE b.id = ? AND b.deleted_at IS NULL
			ON CONFLICT (board_id) DO UPDATE SET hash = excluded.hash, img = excluded.img, doc_seq = excluded.doc_seq,
				items = excluded.items, updated_at = excluded.updated_at`,
			hash, img, items, now, boardID)
		return err
	})
}

func (s *Store) removePreview(ctx context.Context, boardID string) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM board_previews WHERE board_id = ?`, boardID)
		return err
	})
}

func (s *Store) preview(ctx context.Context, boardID string) (img []byte, hash string, err error) {
	err = s.db.R.QueryRowContext(ctx, `SELECT img, hash FROM board_previews WHERE board_id = ?`, boardID).Scan(&img, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", nil
	}
	return img, hash, err
}

// ItemsHeader carries the node count the canvas drew into a preview.
const ItemsHeader = "X-Loom-Items"

// previewItems parses ItemsHeader: a count from 0 to 1e6, else 0.
func previewItems(v string) int {
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 || n > 1_000_000 {
		return 0
	}
	return n
}

// PreviewPath is the URL of a board's preview at hash.
func PreviewPath(boardID, hash string) string { return "/b/" + boardID + "/preview?v=" + hash }

// previewEditor answers the request itself unless a signed-in editor of the
// board in the path made it: 401 when signed out, 404 for an unknown board
// or one the caller cannot see, 403 for viewers and guests.
func (s *Service) previewEditor(w http.ResponseWriter, r *http.Request) (*auth.Principal, bool) {
	p := auth.FromContext(r.Context())
	role, _, err := s.d.Access.ResolveRequest(r, r.PathValue("id"))
	switch {
	case errors.Is(err, access.ErrNotFound) && p == nil:
		s.d.Errors.Unauthenticated(w, r)
	case errors.Is(err, access.ErrNotFound):
		s.d.Errors.Error(w, r, http.StatusNotFound, "No such board.")
	case err != nil:
		s.serverError(w, r, err)
	case role == access.None && p == nil:
		s.d.Errors.Unauthenticated(w, r)
	case role == access.None:
		s.d.Errors.Error(w, r, http.StatusNotFound, "No such board.") // as for an unknown one
	case !role.AtLeast(access.Editor) || p == nil:
		s.d.Errors.Error(w, r, http.StatusForbidden, "Only the board's editors can change its preview.")
	default:
		return p, true
	}
	return nil, false
}

// deletePreview handles DELETE /api/boards/{id}/preview: the canvas sends it
// for a board with nothing on it, so its card shows the kit's empty cover.
// Editors only; 204, also when there was none.
func (s *Service) deletePreview(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.previewEditor(w, r); !ok {
		return
	}
	if err := s.store.removePreview(r.Context(), r.PathValue("id")); err != nil {
		s.serverError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

// putPreview handles PUT /api/boards/{id}/preview. The body is the image
// itself; editors only. 204, or the usual JSON errors.
func (s *Service) putPreview(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	p, ok := s.previewEditor(w, r)
	if !ok {
		return
	}
	if r.ContentLength > MaxPreview {
		s.d.Errors.Error(w, r, http.StatusRequestEntityTooLarge, "That preview is too large.")
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxPreview))
	var mbe *http.MaxBytesError
	switch {
	case errors.As(err, &mbe):
		s.d.Errors.Error(w, r, http.StatusRequestEntityTooLarge, "That preview is too large.")
		return
	case err != nil:
		s.d.Errors.Error(w, r, http.StatusBadRequest, "The upload did not finish.")
		return
	}
	if media.SniffImage(data) == "" {
		s.d.Errors.Error(w, r, http.StatusUnsupportedMediaType, "A preview is a PNG, JPEG or WebP image.")
		return
	}
	if ok, wait := s.previews.Allow(p.UserID + ":" + id); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		s.d.Errors.Error(w, r, http.StatusTooManyRequests, "Too many previews. Try again in a minute.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	select {
	case s.decodes <- struct{}{}:
		defer func() { <-s.decodes }()
	case <-ctx.Done():
		s.d.Errors.Error(w, r, http.StatusServiceUnavailable, "The server is busy. Try again in a moment.")
		return
	}
	img, hash, err := processPreview(ctx, data)
	switch {
	case errors.Is(err, errPreviewType):
		s.d.Errors.Error(w, r, http.StatusUnsupportedMediaType, "A preview is a PNG, JPEG or WebP image.")
		return
	case errors.Is(err, errPreviewSize), errors.Is(err, errPreviewDecode), errors.Is(err, media.ErrImageTooCostly):
		s.d.Errors.Error(w, r, http.StatusUnprocessableEntity, "That preview could not be read.")
		return
	case err != nil:
		if ctx.Err() != nil {
			s.d.Errors.Error(w, r, http.StatusServiceUnavailable, "That preview took too long to process.")
			return
		}
		s.serverError(w, r, err)
		return
	}
	if err := s.store.setPreview(r.Context(), id, img, hash, previewItems(r.Header.Get(ItemsHeader))); err != nil {
		s.serverError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

// servePreview handles GET /b/{id}/preview?v={hash}: board viewers and
// above. Anyone else, and a board with no preview, gets a plain 404 (it
// loads in an <img>, and must not tell a stranger the board exists).
func (s *Service) servePreview(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	role, _, err := s.d.Access.ResolveRequest(r, id)
	if err != nil && !errors.Is(err, access.ErrNotFound) {
		s.serverError(w, r, err)
		return
	}
	var img []byte
	var hash string
	if role.AtLeast(access.Viewer) {
		if img, hash, err = s.store.preview(r.Context(), id); err != nil {
			s.serverError(w, r, err)
			return
		}
	}
	h := w.Header()
	web.SetRawHeaders(h)
	if img == nil {
		h.Set("Cache-Control", "no-store")
		http.Error(w, "Not found.", http.StatusNotFound)
		return
	}
	h.Set("Content-Type", "image/jpeg")
	h.Set("Content-Disposition", "inline")
	h.Set("ETag", `"`+hash+`"`)
	if r.URL.Query().Get("v") == hash {
		h.Set("Cache-Control", "private, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "private, no-cache")
	}
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(img))
}
