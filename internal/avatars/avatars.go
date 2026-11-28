// Package avatars is the profile picture a user uploads once and every place
// a person appears shows: the board's presence strip, member lists, the
// header and the admin table.
//
// The upload is sniffed, decoded under media's caps, cropped to a square and
// stored at 64 and 256 px (SizeSmall, SizeLarge) in user_avatars. The
// original is never kept or served. Served images are versioned by a hash
// (/avatars/{userId}/{size}?v={hash}), so they cache for a year, and only a
// signed-in session can fetch them: guests never get avatar URLs, because the
// sync sidecar anonymises every collaborator it shows them.
package avatars

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/db"
	"github.com/Battleroid/loom/internal/media"
	"github.com/Battleroid/loom/internal/ratelimit"
	"github.com/Battleroid/loom/internal/web"
)

// Deps are what the service needs.
type Deps struct {
	DB     *db.DB
	Log    *slog.Logger
	Errors *web.ErrorPages
	Now    func() time.Time
	// UploadLimit limits uploads per user (each costs a decode). nil: 10 a
	// minute with a burst of 5.
	UploadLimit *ratelimit.Limiter
	// MaxUpload overrides MaxUpload (tests).
	MaxUpload int64
}

// Service is the avatars feature.
type Service struct {
	d Deps
	// decodes limits concurrent decodes; each can take up to ~160 MB.
	decodes chan struct{}
}

// New builds the service.
func New(d Deps) *Service {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.UploadLimit == nil {
		d.UploadLimit = ratelimit.New(10, time.Minute, 5)
	}
	if d.MaxUpload <= 0 {
		d.MaxUpload = MaxUpload
	}
	return &Service{d: d, decodes: make(chan struct{}, 2)}
}

// Register adds the routes.
func (s *Service) Register(r *web.Router) {
	r.HandleFunc("GET /api/me/avatar", s.status, web.SignedIn(), web.MFASetup())
	r.HandleFunc("POST /api/me/avatar", s.upload, web.SignedIn(), web.LargeBody())
	r.HandleFunc("DELETE /api/me/avatar", s.delete, web.SignedIn())
	r.HandleFunc("GET /avatars/{user}/{size}", s.serve, web.SignedIn(), web.MFASetup())
}

// Info is what the avatar API answers: the avatar's URLs, or null for none.
type Info struct {
	URL    string `json:"url"`    // 64 px
	URL256 string `json:"url256"` // 256 px
	Hash   string `json:"hash"`
}

func info(userID, hash string) *Info {
	if hash == "" {
		return nil
	}
	return &Info{URL: Path(userID, SizeSmall, hash), URL256: Path(userID, SizeLarge, hash), Hash: hash}
}

func (s *Service) serverError(w http.ResponseWriter, r *http.Request, err error) {
	s.d.Log.ErrorContext(r.Context(), "avatars", "route", r.Pattern, "err", err)
	s.d.Errors.Error(w, r, http.StatusInternalServerError, "Something went wrong.")
}

// status handles GET /api/me/avatar: {"name","username","avatar":{url,url256,hash}|null}.
// name is the display name the initials come from.
func (s *Service) status(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	hash, err := s.hashOf(r.Context(), p.UserID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	name := p.Username
	var display string
	if err := s.d.DB.R.QueryRowContext(r.Context(), `SELECT coalesce(display_name, '') FROM users WHERE id = ?`, p.UserID).Scan(&display); err == nil && strings.TrimSpace(display) != "" {
		name = strings.TrimSpace(display)
	}
	web.JSON(w, http.StatusOK, map[string]any{"name": name, "username": p.Username, "avatar": info(p.UserID, hash)})
}

// upload handles POST /api/me/avatar. The body is the image itself (PNG,
// JPEG, WebP or GIF, up to MaxUpload); the Content-Type is ignored.
func (s *Service) upload(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if r.ContentLength > s.d.MaxUpload {
		s.tooLarge(w, r)
		return
	}
	rc := http.NewResponseController(w)
	body := http.MaxBytesReader(w, r.Body, s.d.MaxUpload)
	// A slow upload may take as long as it needs, a stalled one is cut.
	data, err := io.ReadAll(&idleReader{r: body, rc: rc})
	var mbe *http.MaxBytesError
	switch {
	case errors.As(err, &mbe):
		s.tooLarge(w, r)
		return
	case err != nil:
		s.d.Errors.Error(w, r, http.StatusBadRequest, "The upload did not finish.")
		return
	case len(data) == 0:
		s.d.Errors.Error(w, r, http.StatusBadRequest, "That file is empty.")
		return
	}

	// Only a real image costs a decode, so only it spends the budget: a wrong
	// file is turned away first, for free.
	if media.SniffImage(data) != "" {
		if ok, wait := s.d.UploadLimit.Allow("avatar:" + p.UserID); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
			s.d.Errors.Error(w, r, http.StatusTooManyRequests, "Too many uploads. Try again in a minute.")
			return
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	select {
	case s.decodes <- struct{}{}:
		defer func() { <-s.decodes }()
	case <-ctx.Done():
		s.d.Errors.Error(w, r, http.StatusServiceUnavailable, "The server is busy. Try again in a moment.")
		return
	}
	res, err := Process(ctx, data)
	switch {
	case errors.Is(err, ErrType):
		s.d.Errors.Error(w, r, http.StatusUnsupportedMediaType, "Choose a PNG, JPEG, WebP or GIF image.")
		return
	case errors.Is(err, ErrTooLarge):
		s.d.Errors.Error(w, r, http.StatusUnprocessableEntity, "That image is too large to use. Try one under about 40 megapixels.")
		return
	case errors.Is(err, ErrUnreadable):
		s.d.Errors.Error(w, r, http.StatusUnprocessableEntity, "That image could not be read. Try another file.")
		return
	case err != nil:
		if ctx.Err() != nil {
			s.d.Errors.Error(w, r, http.StatusServiceUnavailable, "That image took too long to process. Try a smaller one.")
			return
		}
		s.serverError(w, r, err)
		return
	}
	audit := accounts.Actor(r)
	audit.Action, audit.Target = "user.avatar_set", "user:"+p.UserID
	if err := s.set(r.Context(), p.UserID, res, audit); err != nil {
		s.serverError(w, r, err)
		return
	}
	web.JSON(w, http.StatusOK, map[string]any{"avatar": info(p.UserID, res.Hash)})
}

func (s *Service) tooLarge(w http.ResponseWriter, r *http.Request) {
	s.d.Errors.Error(w, r, http.StatusRequestEntityTooLarge, "That file is too large. The most is "+strconv.FormatInt(s.d.MaxUpload>>20, 10)+" MB.")
}

// delete handles DELETE /api/me/avatar. It is idempotent.
func (s *Service) delete(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	audit := accounts.Actor(r)
	audit.Action, audit.Target = "user.avatar_remove", "user:"+p.UserID
	if _, err := s.remove(r.Context(), p.UserID, audit); err != nil {
		s.serverError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

// serve handles GET /avatars/{user}/{size}?v={hash}. A request whose v is the
// current hash is cached for a year; any other (or none) is revalidated, so a
// stale link never pins an old picture.
func (s *Service) serve(w http.ResponseWriter, r *http.Request) {
	size, err := strconv.Atoi(r.PathValue("size"))
	if err != nil || (size != SizeSmall && size != SizeLarge) {
		s.notFound(w)
		return
	}
	av, err := s.get(r.Context(), r.PathValue("user"))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if av == nil {
		s.notFound(w)
		return
	}
	data := av.img256
	if size == SizeSmall {
		data = av.img64
	}
	h := w.Header()
	web.SetRawHeaders(h)
	h.Set("Content-Type", av.mime)
	h.Set("Content-Disposition", "inline")
	h.Set("ETag", `"`+av.hash+"-"+strconv.Itoa(size)+`"`)
	if r.URL.Query().Get("v") == av.hash {
		// Private: only a signed-in session may have it, so no shared cache.
		h.Set("Cache-Control", "private, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "private, no-cache")
	}
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
}

func (s *Service) notFound(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	web.SetRawHeaders(w.Header())
	http.Error(w, "Not found.", http.StatusNotFound)
}

// idleReader pushes the connection's read deadline forward as data arrives.
type idleReader struct {
	r    io.Reader
	rc   *http.ResponseController
	next time.Time
}

const uploadIdle = 30 * time.Second

func (ir *idleReader) Read(p []byte) (int, error) {
	if now := time.Now(); now.After(ir.next) {
		_ = ir.rc.SetReadDeadline(now.Add(uploadIdle)) // tests' writers can't take deadlines
		ir.next = now.Add(time.Second)
	}
	return ir.r.Read(p)
}
