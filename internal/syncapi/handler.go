package syncapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/Battleroid/loom/internal/db"
	"github.com/Battleroid/loom/internal/synckey"
)

// Body limits. A document is capped at 50 MiB of encoded state by the
// sidecar; base64 adds a third, and the projection rides along.
const (
	MaxUpdatesBody  = 64 << 20
	MaxSnapshotBody = 192 << 20
)

// Deps are the API's dependencies.
type Deps struct {
	DB     *db.DB
	Log    *slog.Logger
	Bearer string // synckey.Bearer(LOOM_SYNC_SECRET)
}

// API serves /internal/* for the sidecar.
type API struct {
	d     Deps
	store *Store
}

// New builds the API.
func New(d Deps) *API { return &API{d: d, store: NewStore(d.DB)} }

// Store returns the doc store (tests, export).
func (a *API) Store() *Store { return a.store }

// Handler returns the internal listener's handler. Every route needs the
// internal bearer; cookies are never read.
func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /internal/healthz", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("GET /internal/docs/{id}", a.load)
	mux.HandleFunc("POST /internal/docs/{id}/updates", a.updates)
	mux.HandleFunc("PUT /internal/docs/{id}/snapshot", a.snapshot)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { fail(w, http.StatusNotFound, "Not found.") })
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !synckey.Check(r, a.d.Bearer) {
			fail(w, http.StatusUnauthorized, "Bad internal credentials.")
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func (a *API) serverError(w http.ResponseWriter, r *http.Request, err error) {
	a.d.Log.ErrorContext(r.Context(), "syncapi", "route", r.Pattern, "err", err)
	fail(w, http.StatusInternalServerError, "Something went wrong.")
}

func decode(w http.ResponseWriter, r *http.Request, limit int64, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	if err := dec.Decode(v); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			fail(w, http.StatusRequestEntityTooLarge, "Request body is too large.")
			return false
		}
		fail(w, http.StatusBadRequest, "Invalid JSON.")
		return false
	}
	return true
}

type updateJSON struct {
	Seq  int64  `json:"seq"`
	Data string `json:"data"`
}

func (a *API) load(w http.ResponseWriter, r *http.Request) {
	doc, err := a.store.Load(r.Context(), r.PathValue("id"))
	if errors.Is(err, ErrNotFound) {
		fail(w, http.StatusNotFound, "No such board.")
		return
	}
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	var snap *string
	if doc.Snapshot != nil {
		s := base64.StdEncoding.EncodeToString(doc.Snapshot)
		snap = &s
	}
	ups := make([]updateJSON, 0, len(doc.Updates))
	for _, u := range doc.Updates {
		ups = append(ups, updateJSON{Seq: u.Seq, Data: base64.StdEncoding.EncodeToString(u.Data)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"snapshot": snap, "snapshotSeq": doc.SnapshotSeq, "updates": ups})
}

func (a *API) updates(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Updates []string `json:"updates"`
	}
	if !decode(w, r, MaxUpdatesBody, &in) {
		return
	}
	raw := make([][]byte, 0, len(in.Updates))
	for _, s := range in.Updates {
		b, err := base64.StdEncoding.DecodeString(s)
		if err != nil || len(b) == 0 {
			fail(w, http.StatusBadRequest, "Each update must be non-empty base64.")
			return
		}
		raw = append(raw, b)
	}
	seqs, err := a.store.Append(r.Context(), r.PathValue("id"), raw)
	if errors.Is(err, ErrNotFound) {
		fail(w, http.StatusNotFound, "No such board.")
		return
	}
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"seqs": seqs})
}

func (a *API) snapshot(w http.ResponseWriter, r *http.Request) {
	var in struct {
		CoversSeq  *int64          `json:"coversSeq"`
		State      string          `json:"state"`
		Projection json.RawMessage `json:"projection"`
		Refs       Refs            `json:"refs"`
	}
	if !decode(w, r, MaxSnapshotBody, &in) {
		return
	}
	state, err := base64.StdEncoding.DecodeString(in.State)
	if in.CoversSeq == nil || *in.CoversSeq < 0 || err != nil || len(state) == 0 {
		fail(w, http.StatusBadRequest, "Send coversSeq and a non-empty base64 state.")
		return
	}
	proj := bytes.TrimSpace(in.Projection)
	if len(proj) == 0 || proj[0] != '{' || !json.Valid(proj) {
		fail(w, http.StatusBadRequest, "The projection must be a JSON object.")
		return
	}
	err = a.store.PutSnapshot(r.Context(), r.PathValue("id"), Snapshot{
		CoversSeq: *in.CoversSeq, State: state, Projection: proj, Refs: in.Refs,
	})
	switch {
	case errors.Is(err, ErrNotFound):
		fail(w, http.StatusNotFound, "No such board.")
	case errors.Is(err, ErrStale):
		fail(w, http.StatusConflict, "A newer snapshot is stored.")
	case err != nil:
		a.serverError(w, r, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
