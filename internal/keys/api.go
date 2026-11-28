package keys

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/ids"
	"github.com/Battleroid/loom/internal/web"
)

// MaxExpiresIn is the longest expiry a key can be given (0 is never).
const MaxExpiresIn = 5 * 365 * 24 * time.Hour

// Register adds the key management routes. They are session only: a key
// can never list, make or revoke keys (the router refuses bearer requests
// on SignedIn routes).
func (s *Service) Register(r *web.Router) {
	r.HandleFunc("GET /api/me/keys", s.apiList, web.SignedIn())
	r.HandleFunc("POST /api/me/keys", s.apiCreate, web.SignedIn())
	r.HandleFunc("DELETE /api/me/keys/{id}", s.apiRevoke, web.SignedIn())
}

// KeyJSON is a key as the API shows it. There is never a token here.
type KeyJSON struct {
	ID         string       `json:"id"`
	Name       string       `json:"name"`
	Scopes     []auth.Scope `json:"scopes"`
	Hint       string       `json:"hint"` // loom_…abcd
	CreatedAt  time.Time    `json:"createdAt"`
	ExpiresAt  *time.Time   `json:"expiresAt"`
	LastUsedAt *time.Time   `json:"lastUsedAt"`
	Status     string       `json:"status"` // active | expired | revoked
}

func (s *Service) toJSON(k *Key) KeyJSON {
	scopes := k.Scopes
	if scopes == nil {
		scopes = []auth.Scope{}
	}
	return KeyJSON{
		ID: k.ID, Name: k.Name, Scopes: scopes, Hint: tokenPrefix + "…" + k.Hint,
		CreatedAt: k.CreatedAt, ExpiresAt: k.ExpiresAt, LastUsedAt: k.LastUsedAt, Status: k.Status(s.now()),
	}
}

// sessionOnly guards against a key principal even if a route is ever
// declared with a Scope by mistake.
func sessionOnly(p *auth.Principal) bool { return p != nil && !p.ViaKey() }

func (s *Service) apiList(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if !sessionOnly(p) {
		s.d.Errors.Error(w, r, http.StatusForbidden, "API keys are managed from a browser session.")
		return
	}
	list, err := s.store.List(r.Context(), p.UserID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	out := make([]KeyJSON, 0, len(list))
	for _, k := range list {
		if k.Status(s.now()) == StatusRevoked {
			continue // revoked keys leave the list; the audit log keeps them
		}
		out = append(out, s.toJSON(k))
	}
	web.JSON(w, http.StatusOK, map[string]any{"keys": out})
}

type createIn struct {
	Name      string   `json:"name"`
	Scopes    []string `json:"scopes"`
	ExpiresIn int64    `json:"expiresIn"` // seconds; 0 or absent: never
}

// Validate checks a create request and returns the key to make.
func Validate(in createIn, now time.Time) (NewKey, error) {
	var nk NewKey
	nk.Name = strings.TrimSpace(in.Name)
	if nk.Name == "" {
		return nk, web.Errorf(http.StatusUnprocessableEntity, "Give the key a name.")
	}
	if utf8.RuneCountInString(nk.Name) > MaxNameLen || !utf8.ValidString(nk.Name) {
		return nk, web.Errorf(http.StatusUnprocessableEntity, "Key names are at most %d characters.", MaxNameLen)
	}
	if strings.IndexFunc(nk.Name, unicode.IsControl) >= 0 {
		return nk, web.Errorf(http.StatusUnprocessableEntity, "Key names can't contain control characters.")
	}
	for _, name := range in.Scopes {
		sc := auth.Scope(name)
		if !sc.Valid() {
			return nk, web.Errorf(http.StatusUnprocessableEntity, "Unknown scope %q.", name)
		}
		if !slices.Contains(nk.Scopes, sc) {
			nk.Scopes = append(nk.Scopes, sc)
		}
	}
	if len(nk.Scopes) == 0 {
		return nk, web.Errorf(http.StatusUnprocessableEntity, "Choose at least one scope.")
	}
	// Keep display order whatever the request's order.
	slices.SortFunc(nk.Scopes, func(a, b auth.Scope) int { return slices.Index(auth.AllScopes, a) - slices.Index(auth.AllScopes, b) })
	if in.ExpiresIn < 0 || in.ExpiresIn > int64(MaxExpiresIn/time.Second) {
		return nk, web.Errorf(http.StatusUnprocessableEntity, "expiresIn must be between 0 (never) and %d seconds.", int64(MaxExpiresIn/time.Second))
	}
	if in.ExpiresIn > 0 {
		exp := now.Add(time.Duration(in.ExpiresIn) * time.Second).UTC().Truncate(time.Millisecond)
		nk.ExpiresAt = &exp
	}
	return nk, nil
}

func (s *Service) apiCreate(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if !sessionOnly(p) {
		s.d.Errors.Error(w, r, http.StatusForbidden, "API keys are managed from a browser session.")
		return
	}
	var in createIn
	if err := web.DecodeJSON(r, &in); err != nil {
		s.apiError(w, r, err)
		return
	}
	nk, err := Validate(in, s.now())
	if err != nil {
		s.apiError(w, r, err)
		return
	}
	token, k, err := s.store.Create(r.Context(), p.UserID, nk, accounts.Actor(r))
	if errors.Is(err, ErrTooManyKeys) {
		s.d.Errors.Error(w, r, http.StatusConflict, "You have "+strconv.Itoa(MaxActiveKeys)+" active keys. Revoke one first.")
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	web.JSON(w, http.StatusCreated, map[string]any{"key": s.toJSON(k), "token": token})
}

func (s *Service) apiRevoke(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if !sessionOnly(p) {
		s.d.Errors.Error(w, r, http.StatusForbidden, "API keys are managed from a browser session.")
		return
	}
	id := r.PathValue("id")
	if !ids.Valid(id) {
		s.d.Errors.NotFound(w, r)
		return
	}
	err := s.store.Revoke(r.Context(), p.UserID, id, accounts.Actor(r))
	if errors.Is(err, ErrNotFound) {
		s.d.Errors.Error(w, r, http.StatusNotFound, "No such key.")
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) apiError(w http.ResponseWriter, r *http.Request, err error) {
	var ae *web.APIError
	if errors.As(err, &ae) {
		s.d.Errors.Error(w, r, ae.Status, ae.Msg)
		return
	}
	s.serverError(w, r, err)
}

func (s *Service) serverError(w http.ResponseWriter, r *http.Request, err error) {
	s.log.ErrorContext(r.Context(), "keys", "route", r.Pattern, "err", err)
	s.d.Errors.Error(w, r, http.StatusInternalServerError, "Something went wrong.")
}
