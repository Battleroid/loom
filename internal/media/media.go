// Package media stores and serves the files people put on boards: images
// (GIF and WebP included), video, audio and any other file
// (docs/contracts.md, "Go HTTP surface", M4).
//
//	POST /api/boards/{id}/media      editor; the raw file is the body
//	GET  /m/{id}, GET /m/{id}/thumb  viewer or above on the media's board
//	POST /api/media/{id}/copy?to=    editor on both boards
//
// An upload is streamed to a temp file while its sha256 is computed. Its
// kind comes from its first bytes, never from the client's Content-Type or
// the file name. The bytes are stored once per sha under files/media/; each
// upload or copy is its own row on one board. A sweeper (gc.go) removes
// rows the board's document stopped referencing, after grace periods.
package media

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"math"
	"mime"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Battleroid/loom/internal/access"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/db"
	"github.com/Battleroid/loom/internal/ratelimit"
	"github.com/Battleroid/loom/internal/web"
)

// FilenameHeader carries the upload's original name, percent-encoded
// (encodeURIComponent). A header, not the query: proxies log query strings.
const FilenameHeader = "X-Filename"

// NoThumbHeader marks a /thumb 404 for an image that exists but has no
// thumbnail (too large or too costly to decode), as against a missing one.
const NoThumbHeader = "X-Loom-No-Thumb"

// Flusher asks the sync sidecar to write a fresh snapshot of a board, so
// doc_refs is current (syncclient.Client).
type Flusher interface {
	Flush(ctx context.Context, boardID string) error
}

// Deps are the service's dependencies.
type Deps struct {
	DB            *db.DB
	Log           *slog.Logger
	Errors        *web.ErrorPages
	Access        *access.Resolver
	FilesDir      string // LOOM_DATA_DIR/files; blobs go in its media/ folder
	MaxUpload     int64  // LOOM_MAX_UPLOAD
	MaxBoardBytes int64  // LOOM_MAX_BOARD_BYTES
	Flusher       Flusher
	Now           func() time.Time

	// GC: how often the sweeper runs, how long a row stays orphaned before
	// it is deleted, and how old a row must be before it can be.
	GCInterval  time.Duration // default 1 h
	OrphanGrace time.Duration // default 7 days
	MinAge      time.Duration // default 24 h

	// ThumbBudget is the most one thumbnail decode may take (default
	// 20 s); past it the image keeps no thumbnail.
	ThumbBudget time.Duration
	// UploadLimit is the per-user upload limiter. nil: 120 a minute, burst 120.
	UploadLimit *ratelimit.Limiter
}

// Service is the media feature.
type Service struct {
	d     Deps
	blobs blobs
	// blobMu orders "place blob, insert row" against "delete row, unlink
	// blob", so a deduplicated upload never ends up pointing at a blob GC
	// just removed.
	blobMu sync.Mutex
	// thumbs limits concurrent full decodes (each can take ~160 MB).
	thumbs chan struct{}
}

// New builds the service.
func New(d Deps) *Service {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.GCInterval <= 0 {
		d.GCInterval = time.Hour
	}
	if d.OrphanGrace <= 0 {
		d.OrphanGrace = 7 * 24 * time.Hour
	}
	if d.MinAge <= 0 {
		d.MinAge = 24 * time.Hour
	}
	if d.ThumbBudget <= 0 {
		d.ThumbBudget = 20 * time.Second
	}
	if d.UploadLimit == nil {
		d.UploadLimit = ratelimit.New(120, time.Minute, 120)
	}
	return &Service{d: d, blobs: blobs{dir: d.FilesDir + string(os.PathSeparator) + "media"}, thumbs: make(chan struct{}, 2)}
}

func (s *Service) now() time.Time { return s.d.Now() }

// Register adds the routes.
func (s *Service) Register(r *web.Router) {
	r.HandleFunc("POST /api/boards/{id}/media", s.upload, web.Board(), web.LargeBody())
	r.HandleFunc("GET /m/{id}", s.serveOriginal, web.Board())
	r.HandleFunc("GET /m/{id}/thumb", s.serveThumb, web.Board())
	r.HandleFunc("POST /api/media/{id}/copy", s.copy, web.Board())
}

// role resolves the caller on boardID.
func (s *Service) role(r *http.Request, boardID string) (access.Role, error) {
	role, _, err := s.d.Access.ResolveRequest(r, boardID)
	return role, err
}

func (s *Service) serverError(w http.ResponseWriter, r *http.Request, err error) {
	s.d.Log.ErrorContext(r.Context(), "media", "route", r.Pattern, "err", err)
	s.d.Errors.Error(w, r, http.StatusInternalServerError, "Something went wrong.")
}

// editor answers the request itself unless the caller may edit boardID:
// 404 for an unknown board, 401 for an anonymous caller, 403 otherwise.
func (s *Service) editor(w http.ResponseWriter, r *http.Request, boardID string) bool {
	role, err := s.role(r, boardID)
	anon := auth.FromContext(r.Context()) == nil
	switch {
	case errors.Is(err, access.ErrNotFound) && anon:
		s.d.Errors.Unauthenticated(w, r)
	case errors.Is(err, access.ErrNotFound):
		s.d.Errors.Error(w, r, http.StatusNotFound, "No such board.")
	case err != nil:
		s.serverError(w, r, err)
	case role == access.None && anon:
		s.d.Errors.Unauthenticated(w, r)
	case !role.AtLeast(access.Editor):
		s.d.Errors.Error(w, r, http.StatusForbidden, "Only the board's editors can add media.")
	default:
		return true
	}
	return false
}

func (s *Service) tooLarge(w http.ResponseWriter, r *http.Request) {
	s.d.Errors.Error(w, r, http.StatusRequestEntityTooLarge, "That file is larger than "+humanSize(s.d.MaxUpload)+", the most this server takes.")
}

func (s *Service) quotaFull(w http.ResponseWriter, r *http.Request) {
	s.d.Errors.Error(w, r, http.StatusRequestEntityTooLarge, "This board is full: its media would pass "+humanSize(s.d.MaxBoardBytes)+".")
}

// upload handles POST /api/boards/{id}/media. The body is the file itself;
// its name is in X-Filename. It answers 201 with Info.
func (s *Service) upload(w http.ResponseWriter, r *http.Request) {
	boardID := r.PathValue("id")
	if !s.editor(w, r, boardID) {
		return
	}
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt == "multipart/form-data" {
		s.d.Errors.Error(w, r, http.StatusUnsupportedMediaType, "Send the file itself as the body, not a form.")
		return
	}
	if r.ContentLength > s.d.MaxUpload {
		s.tooLarge(w, r)
		return
	}
	// Each upload may cost a full decode for its thumbnail (C1).
	if ok, wait := s.d.UploadLimit.Allow("upload:" + auth.FromContext(r.Context()).UserID); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		s.d.Errors.Error(w, r, http.StatusTooManyRequests, "Too many uploads at once. Try again in a minute.")
		return
	}
	n, err := used(r.Context(), s.d.DB.R, boardID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if n+max(r.ContentLength, 1) > s.d.MaxBoardBytes {
		s.quotaFull(w, r)
		return
	}
	name, _ := url.PathUnescape(r.Header.Get(FilenameHeader))
	name = cleanName(name)

	m, tmp, thumbTmp, err := s.receive(w, r, boardID, name)
	defer func() {
		_ = os.Remove(tmp)
		if thumbTmp != "" {
			_ = os.Remove(thumbTmp)
		}
	}()
	var ae *web.APIError
	if errors.As(err, &ae) {
		if ae.Status == http.StatusRequestEntityTooLarge {
			s.tooLarge(w, r)
		} else {
			s.d.Errors.Error(w, r, ae.Status, ae.Msg)
		}
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if err := s.commit(r.Context(), m, tmp, thumbTmp, auth.FromContext(r.Context()).UserID); errors.Is(err, errQuota) {
		s.quotaFull(w, r)
		return
	} else if err != nil {
		s.serverError(w, r, err)
		return
	}
	web.JSON(w, http.StatusCreated, m.Info())
}

// receive streams the body to a temp file, hashes and classifies it and
// makes a thumbnail when one is needed. Client errors are *web.APIError.
func (s *Service) receive(w http.ResponseWriter, r *http.Request, boardID, name string) (m *Media, tmp, thumbTmp string, err error) {
	if err := os.MkdirAll(s.blobs.tmpDir(), 0o750); err != nil {
		return nil, "", "", err
	}
	f, err := os.CreateTemp(s.blobs.tmpDir(), "up-*")
	if err != nil {
		return nil, "", "", err
	}
	tmp = f.Name()
	h := sha256.New()
	head := &headWriter{max: sniffLen}
	body := &idleReader{r: r.Body, rc: http.NewResponseController(w)}
	size, err := io.Copy(io.MultiWriter(f, h, head), io.LimitReader(body, s.d.MaxUpload+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, tmp, "", web.Errorf(http.StatusBadRequest, "The upload did not finish.")
	}
	if size > s.d.MaxUpload {
		return nil, tmp, "", web.Errorf(http.StatusRequestEntityTooLarge, "too large")
	}
	if size == 0 {
		return nil, tmp, "", web.Errorf(http.StatusBadRequest, "That file is empty.")
	}
	m = &Media{BoardID: boardID, SHA: hex.EncodeToString(h.Sum(nil)), Size: size, Name: name}
	p, err := s.probe(r.Context(), tmp, m.SHA, head.b, name)
	if err != nil {
		return nil, tmp, "", err
	}
	m.Kind, m.Mime, m.W, m.H, m.ThumbMime = p.kind, p.mime, p.w, p.h, p.thumbMime
	return m, tmp, p.thumbTmp, nil
}

// probed is what probe found out about a received file.
type probed struct {
	kind, mime string
	w, h       int
	thumbMime  string
	thumbTmp   string // the thumbnail's temp file, "" for none
}

// probe classifies a received file from its first bytes and, for an image,
// reads its size and makes a thumbnail when one is needed. Uploads and
// imports share it, so an imported file ends up exactly as an upload would.
func (s *Service) probe(ctx context.Context, tmp, sha string, head []byte, name string) (probed, error) {
	var p probed
	p.kind, p.mime = classify(head, name)
	if p.kind != KindImage {
		return p, nil
	}
	// Reuse what an earlier upload of the same bytes found.
	if prev, err := s.bySHA(ctx, sha); err != nil {
		return probed{}, err
	} else if prev != nil && (prev.ThumbMime == "" || exists(s.blobs.thumb(sha))) {
		return probed{kind: prev.Kind, mime: prev.Mime, w: prev.W, h: prev.H, thumbMime: prev.ThumbMime}, nil
	}
	info, err := probeImage(tmp, p.mime)
	if err != nil {
		p.kind, p.mime = KindFile, "application/octet-stream"
		return p, nil
	}
	p.w, p.h = info.W, info.H
	if needsThumb(info) && s.worthDecoding(ctx, tmp, p.mime, info) {
		p.thumbTmp, p.thumbMime, err = s.thumbnail(ctx, tmp, p.mime, info)
		if ctx.Err() != nil {
			return probed{}, ctx.Err()
		}
		if err != nil {
			// The header decoded but the pixels did not (or not in time):
			// still shown by the browser if it can, with no thumbnail.
			s.d.Log.WarnContext(ctx, "media: thumbnail", "err", err)
			p.thumbTmp, p.thumbMime = "", ""
		}
	}
	return p, nil
}

// worthDecoding says whether an image may be decoded for a thumbnail:
// within the pixel and memory caps, and for a JPEG, a scan count and decode
// work its markers show are sane (C1). Otherwise it keeps no thumbnail.
func (s *Service) worthDecoding(ctx context.Context, tmp, mime string, info imageInfo) bool {
	if !decodable(info) {
		return false
	}
	if mime == "image/jpeg" {
		scans, work, blocks, err := jpegCost(tmp)
		if errors.Is(err, errJPEGCost) {
			s.d.Log.WarnContext(ctx, "media: jpeg too costly to thumbnail", "scans", scans, "work", work, "blocks", blocks)
			return false
		}
	}
	return true
}

// errThumbTime means the decode ran out of ThumbBudget.
var errThumbTime = errors.New("media: thumbnail took too long")

// thumbnail makes the thumbnail under the decode semaphore and within
// ThumbBudget. Waiting for a slot ends with ctx. A decode past the budget
// is abandoned: its goroutine keeps the slot until it really stops (so
// abandoned decodes never pile up past the semaphore) and removes its own
// output.
func (s *Service) thumbnail(ctx context.Context, tmp, mime string, info imageInfo) (string, string, error) {
	select {
	case s.thumbs <- struct{}{}:
	case <-ctx.Done():
		return "", "", ctx.Err()
	}
	dctx, cancel := context.WithTimeout(ctx, s.d.ThumbBudget)
	dst := tmp + ".thumb"
	type result struct {
		typ string
		err error
	}
	done := make(chan result, 1)
	go func() {
		defer func() { <-s.thumbs }()
		typ, err := makeThumb(dctx, tmp, mime, info, dst)
		done <- result{typ, err}
	}()
	select {
	case r := <-done:
		cancel()
		if r.err != nil {
			_ = os.Remove(dst)
			if dctx.Err() != nil && ctx.Err() == nil {
				r.err = errThumbTime
			}
			return "", "", r.err
		}
		return dst, r.typ, nil
	case <-dctx.Done():
		go func() {
			<-done
			cancel()
			_ = os.Remove(dst)
		}()
		if ctx.Err() != nil {
			return "", "", ctx.Err()
		}
		return "", "", errThumbTime
	}
}

// commit places the blob and inserts the row, under blobMu.
func (s *Service) commit(ctx context.Context, m *Media, tmp, thumbTmp, userID string) error {
	s.blobMu.Lock()
	defer s.blobMu.Unlock()
	created, err := s.blobs.place(tmp, m.SHA, thumbTmp)
	if err != nil {
		return err
	}
	if err := s.insert(ctx, m, userID); err != nil {
		if created {
			if used, uerr := s.shaInUse(ctx, m.SHA); uerr == nil && !used {
				_ = s.blobs.remove(m.SHA)
			}
		}
		return err
	}
	return nil
}

// copy handles POST /api/media/{id}/copy?to={board}: a new row on the
// target board sharing the same blob (pasting across boards).
func (s *Service) copy(w http.ResponseWriter, r *http.Request) {
	src, err := s.get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if src == nil {
		s.d.Errors.Error(w, r, http.StatusNotFound, "No such media.")
		return
	}
	role, err := s.role(r, src.BoardID)
	if err != nil && !errors.Is(err, access.ErrNotFound) {
		s.serverError(w, r, err)
		return
	}
	if !role.AtLeast(access.Viewer) {
		if auth.FromContext(r.Context()) == nil {
			s.d.Errors.Unauthenticated(w, r)
		} else {
			s.d.Errors.Error(w, r, http.StatusNotFound, "No such media.")
		}
		return
	}
	if !role.AtLeast(access.Editor) {
		s.d.Errors.Error(w, r, http.StatusForbidden, "Only the source board's editors can copy its media.")
		return
	}
	to := r.URL.Query().Get("to")
	if to == "" {
		s.d.Errors.Error(w, r, http.StatusBadRequest, "Say which board to copy to (?to=).")
		return
	}
	if !s.editor(w, r, to) {
		return
	}
	m := *src
	m.BoardID = to
	s.blobMu.Lock()
	if !exists(s.blobs.path(m.SHA)) {
		s.blobMu.Unlock()
		s.serverError(w, r, errors.New("media: blob missing for "+src.ID))
		return
	}
	err = s.insert(r.Context(), &m, auth.FromContext(r.Context()).UserID)
	s.blobMu.Unlock()
	if errors.Is(err, errQuota) {
		s.quotaFull(w, r)
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	web.JSON(w, http.StatusCreated, m.Info())
}

// readable looks up the media in the path and checks the caller can view
// its board. Anyone who can't gets a plain 404, never a sign-in redirect:
// these URLs load in <img> and <video>, and a 404 does not tell a stranger
// the id exists.
func (s *Service) readable(w http.ResponseWriter, r *http.Request) *Media {
	m, err := s.get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.serverError(w, r, err)
		return nil
	}
	if m != nil {
		role, err := s.role(r, m.BoardID)
		if err != nil && !errors.Is(err, access.ErrNotFound) {
			s.serverError(w, r, err)
			return nil
		}
		if role.AtLeast(access.Viewer) {
			return m
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, "Not found.", http.StatusNotFound)
	return nil
}

func (s *Service) serveOriginal(w http.ResponseWriter, r *http.Request) {
	m := s.readable(w, r)
	if m == nil {
		return
	}
	s.serveFile(w, r, s.blobs.path(m.SHA), m.Mime, `"`+m.SHA+`"`, m.Name, m.Kind != KindFile)
}

// serveThumb serves the thumbnail; an image too small to have one gets its
// original. Other kinds have none.
func (s *Service) serveThumb(w http.ResponseWriter, r *http.Request) {
	m := s.readable(w, r)
	if m == nil {
		return
	}
	s.sendThumb(w, r, m)
}

func (s *Service) sendThumb(w http.ResponseWriter, r *http.Request, m *Media) {
	switch {
	case m.Kind == KindImage && m.ThumbMime != "":
		s.serveFile(w, r, s.blobs.thumb(m.SHA), m.ThumbMime, `"`+m.SHA+`.t"`, thumbName(m.Name, m.ThumbMime), true)
	case m.Kind == KindImage && standsIn(m):
		s.serveFile(w, r, s.blobs.path(m.SHA), m.Mime, `"`+m.SHA+`"`, m.Name, true)
	case m.Kind == KindImage:
		// Too large (or too costly) for a thumbnail: never the original in
		// its place, which every viewer would download at every zoom (C4).
		// The canvas shows a "large image" card and loads /m/{id} on a click.
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set(NoThumbHeader, "large")
		http.Error(w, "No thumbnail.", http.StatusNotFound)
	default:
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "Not found.", http.StatusNotFound)
	}
}

// serveFile sends a stored file with the raw-content isolation headers.
// Only allowlisted types are inline; everything else downloads as
// application/octet-stream. Range requests (video seeking) and
// If-None-Match against the sha-keyed ETag come from http.ServeContent.
func (s *Service) serveFile(w http.ResponseWriter, r *http.Request, file, typ, etag, name string, inlineOK bool) {
	f, err := os.Open(file) // #nosec G304 -- a path built from a sha we stored
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	defer func() { _ = f.Close() }()
	h := w.Header()
	web.SetRawHeaders(h)
	disp := "attachment"
	if _, ok := inline[typ]; ok && inlineOK && r.URL.Query().Get("download") == "" {
		disp = "inline"
	} else {
		typ = "application/octet-stream"
	}
	h.Set("Content-Type", typ)
	h.Set("Content-Disposition", contentDisposition(disp, name))
	h.Set("ETag", etag)
	// Private: the browser may keep it, shared caches may not (access is
	// per person). Revalidation goes through the access check again.
	h.Set("Cache-Control", "private, max-age=86400")
	http.ServeContent(w, r, "", time.Time{}, f)
}

// contentDisposition builds the header with a safe filename (RFC 6266;
// non-ASCII names go in filename* through mime.FormatMediaType).
func contentDisposition(disp, name string) string {
	if v := mime.FormatMediaType(disp, map[string]string{"filename": name}); v != "" {
		return v
	}
	return disp
}

func thumbName(name, typ string) string {
	base := strings.TrimSuffix(name, pathExt(name))
	if typ == "image/png" {
		return base + ".thumb.png"
	}
	return base + ".thumb.jpg"
}

func pathExt(name string) string {
	if i := strings.LastIndexByte(name, '.'); i > 0 {
		return name[i:]
	}
	return ""
}

// headWriter keeps the first max bytes written to it.
type headWriter struct {
	b   []byte
	max int
}

func (h *headWriter) Write(p []byte) (int, error) {
	if n := h.max - len(h.b); n > 0 {
		h.b = append(h.b, p[:min(n, len(p))]...)
	}
	return len(p), nil
}

// idleReader pushes the connection's read deadline forward as data
// arrives: a slow upload may take as long as it needs, a stalled one is cut
// after uploadIdle.
type idleReader struct {
	r    io.Reader
	rc   *http.ResponseController
	next time.Time
}

const uploadIdle = 60 * time.Second

func (ir *idleReader) Read(p []byte) (int, error) {
	if now := time.Now(); now.After(ir.next) {
		_ = ir.rc.SetReadDeadline(now.Add(uploadIdle)) // tests' writers can't take deadlines
		ir.next = now.Add(time.Second)
	}
	return ir.r.Read(p)
}

func humanSize(n int64) string {
	units := []string{"bytes", "KiB", "MiB", "GiB", "TiB"}
	f := float64(n)
	i := 0
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	return strconv.FormatFloat(math.Round(f*10)/10, 'f', -1, 64) + " " + units[i]
}

// maxStandIn is the largest original /thumb serves for a WebP that has no
// thumbnail but would need one: the decoder can't read animated WebP, which
// browsers play.
const maxStandIn = 16 << 20

// standsIn reports whether an image without a thumbnail is served as its
// own: small enough not to need one, or a WebP within the decode caps and
// small on disk. Anything else (too large, too costly, a failed or timed-out
// decode) is a 404 on /thumb (C4).
func standsIn(m *Media) bool {
	if max(m.W, m.H) <= ThumbSize {
		return true
	}
	return m.Mime == "image/webp" && int64(m.W)*int64(m.H) <= maxPixels && m.Size <= maxStandIn
}
