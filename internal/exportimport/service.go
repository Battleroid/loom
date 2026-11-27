// Package exportimport moves a project between loom instances
// (docs/export-format.md, M6):
//
//	GET  /api/projects/{p}/export[?include=permissions]  project owner or site admin -> loom-export-v1 zip
//	GET  /api/projects/{p}/export?check=1                 the same checks, 204 instead of the file
//	POST /api/import[?addMembers=1]                       signed in -> a new project the caller owns
//
// An export is streamed: board docs (the projection after a sidecar flush,
// plus the Yjs state), the media and unfurl assets the docs reference, and
// manifest.json last, which lists every other entry with its sha256. An
// import validates the whole archive before it writes anything, gives
// everything new ids, rebuilds each doc's Yjs state through the sidecar,
// and commits in one transaction before it moves files into place.
// The CLI (loom-server export / import) calls Export and Import directly.
package exportimport

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Battleroid/loom/internal/access"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/config"
	"github.com/Battleroid/loom/internal/db"
	"github.com/Battleroid/loom/internal/media"
	"github.com/Battleroid/loom/internal/syncclient"
	"github.com/Battleroid/loom/internal/web"
)

// Sync is the part of the sidecar client export and import use.
type Sync interface {
	Flush(ctx context.Context, boardID string) error
	Encode(ctx context.Context, projection json.RawMessage) ([]byte, error)
	Project(ctx context.Context, state []byte) (json.RawMessage, syncclient.Refs, error)
}

// Deps are the service's dependencies.
type Deps struct {
	DB     *db.DB
	Log    *slog.Logger
	Errors *web.ErrorPages // HTTP only
	Access *access.Resolver
	Cfg    *config.Config
	Sync   Sync
	Media  *media.Service
	Now    func() time.Time
	// MaxImport caps an import's size (LOOM_MAX_IMPORT). 0: read the
	// environment, default 2 GiB.
	MaxImport int64
}

// Service is the export and import feature.
type Service struct {
	d    Deps
	sem  chan struct{} // concurrent exports and imports
	dir  string        // files/import: spooled uploads
	udir string        // files/unfurl/tmp: staged unfurl assets
}

// New builds the service.
func New(d Deps) *Service {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	if d.MaxImport <= 0 {
		n, err := MaxImportFromEnv(os.Getenv)
		if err != nil {
			d.Log.Error("LOOM_MAX_IMPORT: using the default", "err", err, "default", defaultMaxBytes)
		}
		d.MaxImport = n
	}
	return &Service{d: d, sem: make(chan struct{}, 2),
		dir:  filepath.Join(d.Cfg.FilesDir, "import"),
		udir: filepath.Join(d.Cfg.FilesDir, "unfurl", "tmp")}
}

// MaxImportFromEnv reads LOOM_MAX_IMPORT (a size such as 2GiB; default
// 2 GiB). On a bad value it returns the default and the error.
func MaxImportFromEnv(getenv func(string) string) (int64, error) {
	v := strings.TrimSpace(getenv("LOOM_MAX_IMPORT"))
	if v == "" {
		return defaultMaxBytes, nil
	}
	n, err := config.ParseSize(v)
	if err != nil || n <= 0 {
		if err == nil {
			err = errors.New("must be positive")
		}
		return defaultMaxBytes, err
	}
	return n, nil
}

// MaxImport is the largest import this server takes.
func (s *Service) MaxImport() int64 { return s.d.MaxImport }

// Register adds the routes.
func (s *Service) Register(r *web.Router) {
	r.HandleFunc("GET /api/projects/{p}/export", s.export, web.SignedIn())
	r.HandleFunc("POST /api/import", s.importHandler, web.SignedIn(), web.LargeBody())
}

func (s *Service) acquire(ctx context.Context) error {
	select {
	case s.sem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) release() { <-s.sem }

func (s *Service) fail(w http.ResponseWriter, r *http.Request, err error) {
	var ae *web.APIError
	if errors.As(err, &ae) {
		s.d.Errors.Error(w, r, ae.Status, ae.Msg)
		return
	}
	if errors.Is(err, context.Canceled) {
		return
	}
	s.d.Log.ErrorContext(r.Context(), "exportimport", "route", r.Pattern, "err", err)
	s.d.Errors.Error(w, r, http.StatusInternalServerError, "Something went wrong.")
}

// export handles GET /api/projects/{p}/export.
func (s *Service) export(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("p")
	role, err := s.d.Access.ProjectRole(r.Context(), auth.FromContext(r.Context()), id)
	switch {
	case errors.Is(err, access.ErrNotFound):
		s.d.Errors.Error(w, r, http.StatusNotFound, "No such project.")
		return
	case err != nil:
		s.fail(w, r, err)
		return
	case role == access.None:
		s.d.Errors.Error(w, r, http.StatusNotFound, "No such project.")
		return
	case !role.AtLeast(access.Owner):
		s.d.Errors.Error(w, r, http.StatusForbidden, "Only the project's owners can export it.")
		return
	}
	if err := s.acquire(r.Context()); err != nil {
		return
	}
	defer s.release()
	opts := ExportOptions{Permissions: r.URL.Query().Get("include") == "permissions"}
	plan, err := s.PrepareExport(r.Context(), id, opts)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if r.URL.Query().Get("check") != "" {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/zip")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": downloadName(plan.project.Slug)}))
	h.Set("Cache-Control", "no-store")
	if err := plan.Write(r.Context(), w); err != nil {
		// Too late for an error answer: cut the connection so the browser
		// reports a failed download instead of keeping a truncated zip.
		if !errors.Is(err, context.Canceled) {
			s.d.Log.ErrorContext(r.Context(), "export failed mid-stream", "project", id, "err", err)
		}
		panic(http.ErrAbortHandler)
	}
}

func downloadName(slug string) string {
	return strings.TrimSuffix(FileName, ".zip") + "-" + slug + ".zip"
}

// importHandler handles POST /api/import: the zip itself as the body, or a
// multipart form whose "file" part is the zip.
func (s *Service) importHandler(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if r.ContentLength > s.d.MaxImport {
		s.d.Errors.Error(w, r, http.StatusRequestEntityTooLarge, "That file is larger than "+humanSize(s.d.MaxImport)+", the most this server imports.")
		return
	}
	if err := s.acquire(r.Context()); err != nil {
		return
	}
	defer s.release()
	body := io.Reader(r.Body)
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt == "multipart/form-data" {
		mr, err := r.MultipartReader()
		if err != nil {
			s.d.Errors.Error(w, r, http.StatusBadRequest, "The upload is not a readable form.")
			return
		}
		body = nil
		for {
			part, err := mr.NextPart()
			if err != nil {
				break
			}
			if part.FormName() == "file" {
				body = part
				break
			}
			_ = part.Close()
		}
		if body == nil {
			s.d.Errors.Error(w, r, http.StatusBadRequest, "Choose a file to import.")
			return
		}
	}
	rc := http.NewResponseController(w)
	path, err := s.spool(&idleReader{r: body, rc: rc})
	if path != "" {
		defer func() { _ = os.Remove(path) }()
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := s.Import(r.Context(), path, Importer{ID: p.UserID, Actor: actor(r)}, ImportOptions{AddMembers: r.URL.Query().Get("addMembers") == "1"})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	web.JSON(w, http.StatusCreated, res)
}

// spool copies the upload to a temp file under files/import.
func (s *Service) spool(r io.Reader) (string, error) {
	if err := os.MkdirAll(s.dir, 0o750); err != nil {
		return "", err
	}
	s.cleanSpool()
	f, err := os.CreateTemp(s.dir, "up-*.zip")
	if err != nil {
		return "", err
	}
	n, err := io.Copy(f, io.LimitReader(r, s.d.MaxImport+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	switch {
	case err != nil:
		return f.Name(), web.Errorf(http.StatusBadRequest, "The upload did not finish.")
	case n > s.d.MaxImport:
		return f.Name(), web.Errorf(http.StatusRequestEntityTooLarge, "That file is larger than %s, the most this server imports.", humanSize(s.d.MaxImport))
	case n == 0:
		return f.Name(), web.Errorf(http.StatusBadRequest, "That file is empty.")
	}
	return f.Name(), nil
}

// cleanSpool drops spooled uploads and staged assets a crash left behind.
func (s *Service) cleanSpool() {
	for _, dir := range []string{s.dir, s.udir} {
		ents, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range ents {
			if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > 24*time.Hour {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
}

// idleReader pushes the read deadline forward while data arrives, so a
// slow upload may take as long as it needs and a stalled one is cut.
type idleReader struct {
	r    io.Reader
	rc   *http.ResponseController
	next time.Time
}

func (ir *idleReader) Read(p []byte) (int, error) {
	if now := time.Now(); now.After(ir.next) {
		_ = ir.rc.SetReadDeadline(now.Add(60 * time.Second))
		ir.next = now.Add(time.Second)
	}
	return ir.r.Read(p)
}
