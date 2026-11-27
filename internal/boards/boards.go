// Package boards serves projects and boards: the projects page, the create
// endpoints, the board page that mounts the canvas, and the socket ticket
// endpoint (docs/contracts.md, "Go HTTP surface" and "Socket ticket").
package boards

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/Battleroid/loom/internal/access"
	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/db"
	"github.com/Battleroid/loom/internal/tickets"
	"github.com/Battleroid/loom/internal/web"
)

// The canvas bundle's files under static/ (built by web/canvas, optional).
const (
	canvasJS  = "canvas/canvas.js"
	canvasCSS = "canvas/canvas.css"
)

// Deps are the service's dependencies.
type Deps struct {
	DB        *db.DB
	Log       *slog.Logger
	Render    *web.Renderer
	Errors    *web.ErrorPages
	Access    *access.Resolver
	TicketKey []byte // synckey.Ticket(LOOM_SYNC_SECRET)
	Now       func() time.Time
}

// Service is the boards feature.
type Service struct {
	d     Deps
	store *Store
}

// New builds the service.
func New(d Deps) *Service {
	if d.Now == nil {
		d.Now = time.Now
	}
	return &Service{d: d, store: NewStore(d.DB)}
}

// Store returns the project and board store.
func (s *Service) Store() *Store { return s.store }

// Register adds the routes.
func (s *Service) Register(r *web.Router) {
	r.HandleFunc("GET /{$}", s.home, web.SignedIn())
	r.HandleFunc("POST /api/projects", s.createProject, web.SignedIn())
	r.HandleFunc("POST /api/projects/{p}/boards", s.createBoard, web.SignedIn())
	r.HandleFunc("GET /b/{id}", s.boardPage, web.Board())
	r.HandleFunc("POST /api/boards/{id}/ticket", s.ticket, web.Board())
}

// viewLink reads the anonymous viewer's share link from the loom_view
// cookie. Share links are M1; until then there is none.
func (s *Service) viewLink(*http.Request) *access.ViewLink { return nil }

func (s *Service) serverError(w http.ResponseWriter, r *http.Request, err error) {
	s.d.Log.ErrorContext(r.Context(), "boards", "route", r.Pattern, "err", err)
	s.d.Errors.Error(w, r, http.StatusInternalServerError, "Something went wrong.")
}

// home handles GET /: the user's projects and their boards.
func (s *Service) home(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	projects, err := s.store.Projects(r.Context(), p.UserID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.d.Render.Page(w, r, http.StatusOK, "home/home", web.Page{Title: "Projects", Data: map[string]any{"Projects": projects}})
}

// nameFrom reads "name" from a JSON or form body.
func nameFrom(r *http.Request) (string, error) {
	if web.IsJSONBody(r) {
		var in struct {
			Name string `json:"name"`
		}
		if err := web.DecodeJSON(r, &in); err != nil {
			return "", err
		}
		return in.Name, nil
	}
	return r.PostFormValue("name"), nil
}

// created answers a create: JSON for fetch and API clients, a redirect back
// to the project for a plain form post.
func created(w http.ResponseWriter, r *http.Request, anchor string, v any) {
	if !web.IsJSONBody(r) && !wantsJSON(r) {
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, "/#p-"+anchor, http.StatusSeeOther)
		return
	}
	web.JSON(w, http.StatusCreated, v)
}

func wantsJSON(r *http.Request) bool {
	a := r.Header.Get("Accept")
	return a != "" && (a == "application/json" || len(a) > 16 && a[:16] == "application/json")
}

func (s *Service) fail(w http.ResponseWriter, r *http.Request, err error) {
	var ae *web.APIError
	if errors.As(err, &ae) {
		s.d.Errors.Error(w, r, ae.Status, ae.Msg)
		return
	}
	s.serverError(w, r, err)
}

// createProject handles POST /api/projects {"name"}.
func (s *Service) createProject(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	raw, err := nameFrom(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	name, err := CleanName(raw)
	if err != nil {
		s.d.Errors.Error(w, r, http.StatusUnprocessableEntity, err.Error())
		return
	}
	pr, err := s.store.CreateProject(r.Context(), p.UserID, name, accounts.Actor(r))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	created(w, r, pr.ID, map[string]any{"id": pr.ID, "slug": pr.Slug, "name": pr.Name})
}

// createBoard handles POST /api/projects/{p}/boards {"name"}. It needs owner
// on the project (M0: its owner or an admin).
func (s *Service) createBoard(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	projectID := r.PathValue("p")
	role, err := s.d.Access.ProjectRole(r.Context(), p, projectID)
	if errors.Is(err, access.ErrNotFound) {
		s.d.Errors.Error(w, r, http.StatusNotFound, "No such project.")
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if !role.AtLeast(access.Owner) {
		s.d.Errors.Error(w, r, http.StatusForbidden, "Only the project's owner can add boards.")
		return
	}
	raw, err := nameFrom(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	name, err := CleanName(raw)
	if err != nil {
		s.d.Errors.Error(w, r, http.StatusUnprocessableEntity, err.Error())
		return
	}
	b, err := s.store.CreateBoard(r.Context(), projectID, p.UserID, name, accounts.Actor(r))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	created(w, r, projectID, map[string]any{"id": b.ID, "projectId": b.ProjectID, "name": b.Name, "slug": b.Slug, "url": "/b/" + b.ID})
}

// UserJSON is the identity the canvas and the ticket share: the board
// page's data-user attribute and the ticket response's "user".
type UserJSON struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Color  string `json:"color"`
	Avatar string `json:"avatar"`
}

func userJSON(p *auth.Principal) UserJSON {
	return UserJSON{ID: p.UserID, Name: p.Username, Color: tickets.Color(p.UserID), Avatar: ""}
}

// resolve finds the caller's role on the board in the path and answers the
// request itself when there is none: 404 for an unknown or deleted board,
// sign-in for an anonymous caller, 403 for a signed-in one.
func (s *Service) resolve(w http.ResponseWriter, r *http.Request) (access.Role, *access.Board, bool) {
	p := auth.FromContext(r.Context())
	v := s.viewLink(r)
	role, b, err := s.d.Access.ResolveBoard(r.Context(), p, v, r.PathValue("id"))
	switch {
	case errors.Is(err, access.ErrNotFound):
		if p == nil && v == nil {
			s.d.Errors.Unauthenticated(w, r) // don't tell strangers which boards exist
		} else {
			s.d.Errors.NotFound(w, r)
		}
		return "", nil, false
	case err != nil:
		s.serverError(w, r, err)
		return "", nil, false
	case role == access.None && p == nil:
		s.d.Errors.Unauthenticated(w, r)
		return "", nil, false
	case role == access.None:
		s.d.Errors.Error(w, r, http.StatusForbidden, "You don't have access to this board.")
		return "", nil, false
	}
	return role, b, true
}

// boardPage handles GET /b/{id}: the board chrome and the canvas mount point.
func (s *Service) boardPage(w http.ResponseWriter, r *http.Request) {
	role, b, ok := s.resolve(w, r)
	if !ok {
		return
	}
	var user UserJSON
	if p := auth.FromContext(r.Context()); p != nil {
		user = userJSON(p)
	}
	uj, _ := json.Marshal(user)
	assets := s.d.Render.Assets()
	page := web.Page{Title: b.Name, Data: map[string]any{
		"ID": b.ID, "Name": b.Name, "ProjectID": b.ProjectID, "ProjectName": b.ProjectName,
		"Role": string(role), "UserJSON": string(uj), "Bundle": assets.Has(canvasJS),
	}}
	if assets.Has(canvasJS) {
		page.Scripts = []string{canvasJS}
	}
	if assets.Has(canvasCSS) {
		page.Styles = []string{canvasCSS}
	}
	s.d.Render.Page(w, r, http.StatusOK, "board/board", page)
}

// ticket handles POST /api/boards/{id}/ticket: a 60 s ticket for the
// board's socket.
func (s *Service) ticket(w http.ResponseWriter, r *http.Request) {
	role, b, ok := s.resolve(w, r)
	if !ok {
		return
	}
	p := auth.FromContext(r.Context())
	if p == nil {
		// M1: anonymous view-link viewers get L, "Guest", tickets.GuestColor.
		s.d.Errors.Unauthenticated(w, r)
		return
	}
	user := userJSON(p)
	tok, _, err := tickets.Mint(s.d.TicketKey, tickets.Claims{
		B: b.ID, U: p.UserID, R: string(role), N: user.Name, C: user.Color, A: user.Avatar,
	}, s.d.Now())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	web.JSON(w, http.StatusOK, map[string]any{"ticket": tok, "ws": "/ws/" + b.ID, "role": string(role), "user": user})
}
