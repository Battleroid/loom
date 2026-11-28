// Package prefs stores a user's personal preferences (migration 0760,
// docs/contracts.md "Personal preferences"):
//
//	GET /api/me/prefs  session -> Prefs
//	PUT /api/me/prefs  session, Prefs (every key optional) -> Prefs
//
// A PUT changes only the keys it carries; "" clears one. Unknown keys and
// values are refused (400), so the stored object only ever holds what the
// server knows.
package prefs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/db"
	"github.com/Battleroid/loom/internal/web"
)

// Prefs is a user's preferences. Empty means "not set".
type Prefs struct {
	// LinkShow is the layout of a newly pasted link card on a board with
	// no default of its own: "post" or "media".
	LinkShow string `json:"linkShow"`
}

// Deps are the service's dependencies.
type Deps struct {
	DB     *db.DB
	Log    *slog.Logger
	Errors *web.ErrorPages
	Now    func() time.Time
}

// Service is the preferences feature.
type Service struct{ d Deps }

// New builds the service.
func New(d Deps) *Service {
	if d.Now == nil {
		d.Now = time.Now
	}
	return &Service{d: d}
}

// Register adds the routes.
func (s *Service) Register(r *web.Router) {
	r.HandleFunc("GET /api/me/prefs", s.get, web.SignedIn())
	r.HandleFunc("PUT /api/me/prefs", s.put, web.SignedIn())
}

// Get reads userID's preferences (all empty when none are stored).
func (s *Service) Get(ctx context.Context, userID string) (Prefs, error) {
	var raw string
	err := s.d.DB.R.QueryRowContext(ctx, `SELECT prefs_json FROM user_prefs WHERE user_id = ?`, userID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return Prefs{}, nil
	}
	if err != nil {
		return Prefs{}, err
	}
	var p Prefs
	// A stored value that no longer validates reads as unset.
	_ = json.Unmarshal([]byte(raw), &p)
	if !validLinkShow(p.LinkShow) {
		p.LinkShow = ""
	}
	return p, nil
}

func validLinkShow(v string) bool { return v == "" || v == "post" || v == "media" }

func (s *Service) get(w http.ResponseWriter, r *http.Request) {
	p, err := s.Get(r.Context(), auth.FromContext(r.Context()).UserID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	web.JSON(w, http.StatusOK, p)
}

func (s *Service) put(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := auth.FromContext(ctx).UserID
	var in struct {
		LinkShow *string `json:"linkShow"`
	}
	if err := web.DecodeJSON(r, &in); err != nil {
		var ae *web.APIError
		if errors.As(err, &ae) {
			s.d.Errors.Error(w, r, ae.Status, ae.Msg)
			return
		}
		s.serverError(w, r, err)
		return
	}
	if in.LinkShow != nil && !validLinkShow(*in.LinkShow) {
		s.d.Errors.Error(w, r, http.StatusBadRequest, `linkShow must be "post", "media" or "".`)
		return
	}
	var out Prefs
	err := s.d.DB.Tx(ctx, func(tx *sql.Tx) error {
		var raw string
		err := tx.QueryRowContext(ctx, `SELECT prefs_json FROM user_prefs WHERE user_id = ?`, userID).Scan(&raw)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if raw != "" {
			_ = json.Unmarshal([]byte(raw), &out)
		}
		if in.LinkShow != nil {
			out.LinkShow = *in.LinkShow
		}
		if !validLinkShow(out.LinkShow) {
			out.LinkShow = ""
		}
		b, err := json.Marshal(out)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO user_prefs (user_id, prefs_json, updated_at) VALUES (?, ?, ?)
			ON CONFLICT (user_id) DO UPDATE SET prefs_json = excluded.prefs_json, updated_at = excluded.updated_at`,
			userID, string(b), s.d.Now().UnixMilli())
		return err
	})
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	web.JSON(w, http.StatusOK, out)
}

func (s *Service) serverError(w http.ResponseWriter, r *http.Request, err error) {
	s.d.Log.ErrorContext(r.Context(), "prefs", "route", r.Pattern, "err", err)
	s.d.Errors.Error(w, r, http.StatusInternalServerError, "Something went wrong.")
}
