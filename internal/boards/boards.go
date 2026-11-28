// Package boards serves projects and boards: the projects page, the create,
// rename, delete and archive endpoints, the board page that mounts the
// canvas, and the socket ticket endpoint (docs/contracts.md, "Go HTTP
// surface" and "Socket ticket").
package boards

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/Battleroid/loom/internal/access"
	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/avatars"
	"github.com/Battleroid/loom/internal/clientip"
	"github.com/Battleroid/loom/internal/db"
	"github.com/Battleroid/loom/internal/ratelimit"
	"github.com/Battleroid/loom/internal/share"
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
	TicketKey []byte        // synckey.Ticket(LOOM_SYNC_SECRET)
	Kick      *share.Kicker // nil: no sidecar kicks
	Now       func() time.Time
}

// Service is the boards feature.
type Service struct {
	d     Deps
	store *Store
	// tickets limits ticket minting per principal: each ticket opens a
	// socket, and the first SyncStep1 on it can cost a full encode of the doc.
	tickets *ratelimit.Limiter
	// previews limits preview uploads per user and board, and decodes how
	// many decode at once (preview.go).
	previews *ratelimit.Limiter
	decodes  chan struct{}
}

// Ticket minting: a burst of TicketBurst, then TicketsPerMinute. The canvas
// asks for one per (re)connect, with backoff, so only a flood reaches this.
const (
	TicketsPerMinute = 60
	TicketBurst      = 60
)

// New builds the service.
func New(d Deps) *Service {
	if d.Now == nil {
		d.Now = time.Now
	}
	return &Service{d: d, store: NewStore(d.DB), tickets: ratelimit.New(TicketsPerMinute, time.Minute, TicketBurst).WithClock(d.Now),
		previews: ratelimit.New(PreviewsPerMinute, time.Minute, PreviewBurst).WithClock(d.Now), decodes: make(chan struct{}, 2)}
}

// Store returns the project and board store.
func (s *Service) Store() *Store { return s.store }

// Register adds the routes. Rename, delete and archive need owner; the
// handlers check it (boardOwner, projectOwner).
func (s *Service) Register(r *web.Router) {
	r.HandleFunc("GET /{$}", s.home, web.SignedIn())
	r.HandleFunc("POST /api/projects", s.createProject, web.SignedIn())
	r.HandleFunc("POST /api/projects/{p}/boards", s.createBoard, web.SignedIn())
	r.HandleFunc("PATCH /api/projects/{p}", s.renameProject, web.SignedIn())
	r.HandleFunc("POST /api/projects/{p}/archive", s.archiveProject, web.SignedIn())
	r.HandleFunc("POST /api/projects/{p}/restore", s.restoreProject, web.SignedIn())
	r.HandleFunc("DELETE /api/projects/{p}", s.deleteProject, web.SignedIn())
	r.HandleFunc("PATCH /api/boards/{id}", s.renameBoard, web.SignedIn())
	r.HandleFunc("DELETE /api/boards/{id}", s.deleteBoard, web.SignedIn())
	r.HandleFunc("GET /b/{id}", s.boardPage, web.Board())
	r.HandleFunc("POST /api/boards/{id}/ticket", s.ticket, web.Board())
	r.HandleFunc("PUT /api/boards/{id}/preview", s.putPreview, web.Board())
	r.HandleFunc("DELETE /api/boards/{id}/preview", s.deletePreview, web.Board())
	r.HandleFunc("GET /b/{id}/preview", s.servePreview, web.Board())
}

// viewLink reads the request's view-link grant for the board in the path
// from the loom_view cookie.
func (s *Service) viewLink(r *http.Request) *access.ViewLink {
	return s.d.Access.ViewLinkFor(r, r.PathValue("id"))
}

func (s *Service) serverError(w http.ResponseWriter, r *http.Request, err error) {
	s.d.Log.ErrorContext(r.Context(), "boards", "route", r.Pattern, "err", err)
	s.d.Errors.Error(w, r, http.StatusInternalServerError, "Something went wrong.")
}

// home handles GET /: the projects and boards the user can see. Site admins
// also get "All projects" (everyone else's, with their owners), and
// ?archived=1 adds the archived projects the user may restore.
func (s *Service) home(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p := auth.FromContext(ctx)
	projects, err := s.store.Projects(ctx, p)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	data := map[string]any{"Projects": projects, "Me": p.UserID, "Admin": p.IsAdmin()}
	if p.IsAdmin() {
		mine := map[string]bool{}
		for _, pr := range projects {
			mine[pr.ID] = true
		}
		all, err := s.store.AllProjects(ctx, mine)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		data["AllProjects"] = all
	}
	if r.URL.Query().Get("archived") == "1" {
		archived, err := s.store.ArchivedProjects(ctx, p)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		data["ShowArchived"], data["Archived"] = true, archived
	}
	s.d.Render.Page(w, r, http.StatusOK, "home/home", web.Page{
		Title: "Projects", Scripts: []string{"js/home.js"}, Styles: []string{"css/perms.css"}, Data: data,
	})
}

// restoreProject handles POST /api/projects/{p}/restore: the project's owner
// or a site admin brings an archived project back. Anyone else gets 404, as
// archived projects are invisible to them.
func (s *Service) restoreProject(w http.ResponseWriter, r *http.Request) {
	err := s.store.RestoreProject(r.Context(), auth.FromContext(r.Context()), r.PathValue("p"), accounts.Actor(r))
	if errors.Is(err, ErrGone) {
		s.d.Errors.Error(w, r, http.StatusNotFound, "No archived project of yours has that id.")
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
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
	name, ok := s.cleanName(w, r)
	if !ok {
		return
	}
	pr, err := s.store.CreateProject(r.Context(), p.UserID, name, accounts.Actor(r))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	created(w, r, pr.ID, map[string]any{"id": pr.ID, "slug": pr.Slug, "name": pr.Name})
}

// createBoard handles POST /api/projects/{p}/boards {"name"}. It needs
// editor on the project.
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
	if !role.AtLeast(access.Editor) {
		s.d.Errors.Error(w, r, http.StatusForbidden, "Only the project's owners and editors can add boards.")
		return
	}
	name, ok := s.cleanName(w, r)
	if !ok {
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

func (s *Service) userJSON(r *http.Request, p *auth.Principal) UserJSON {
	name := s.store.DisplayName(r.Context(), p.UserID, p.Username)
	return UserJSON{ID: p.UserID, Name: name, Color: tickets.Color(p.UserID), Avatar: avatars.URL(r.Context(), s.d.DB.R, p.UserID)}
}

// guestJSON is a view-link viewer (docs/contracts.md, "Share links").
var guestJSON = UserJSON{ID: "", Name: "Guest", Color: tickets.GuestColor, Avatar: ""}

// resolve finds the caller's role on the board in the path and answers the
// request itself when there is none: 404 for an unknown or deleted board,
// sign-in for an anonymous caller, 403 for a signed-in one or for a view
// cookie whose link is dead.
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
	case role == access.None && p == nil && v == nil:
		s.d.Errors.Unauthenticated(w, r)
		return "", nil, false
	case role == access.None && p == nil:
		// A view cookie for this board whose link was revoked or expired:
		// 403, so the canvas stops instead of retrying a sign-in error.
		s.d.Errors.Error(w, r, http.StatusForbidden, "This share link no longer works. Ask the board's owner for a new one.")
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
	p := auth.FromContext(r.Context())
	user := guestJSON
	if p != nil && !b.Guest() {
		user = s.userJSON(r, p)
	}
	uj, _ := json.Marshal(user)
	// The project name and the way back to it are for its members only;
	// guests and people one board is shared with see the board alone.
	showProject := false
	if p != nil && !b.Guest() {
		pr, err := s.d.Access.ProjectRole(r.Context(), p, b.ProjectID)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		showProject = pr != access.None
	}
	// An editor whose canvas finds the card's preview missing or behind the
	// doc draws a new one once the board has loaded (preview.go).
	previewStale := false
	if role.AtLeast(access.Editor) && p != nil {
		var err error
		if previewStale, err = s.store.PreviewStale(r.Context(), b.ID); err != nil {
			s.serverError(w, r, err)
			return
		}
	}
	assets := s.d.Render.Assets()
	page := web.Page{Title: b.Name, NoReferrer: b.Guest(), Data: map[string]any{
		"ID": b.ID, "Name": b.Name, "ProjectID": b.ProjectID, "ProjectName": b.ProjectName, "ShowProject": showProject,
		"Role": string(role), "UserJSON": string(uj), "Bundle": assets.Has(canvasJS),
		"CanShare": role.AtLeast(access.Owner), "ViewOnly": role == access.Viewer, "Guest": b.Guest(), "SignedIn": p != nil,
		"PreviewStale": previewStale,
	}}
	page.Scripts = []string{"js/share.js", "js/board.js"}
	page.Styles = []string{"css/perms.css"}
	if assets.Has(canvasJS) {
		page.Scripts = append(page.Scripts, canvasJS)
	}
	if assets.Has(canvasCSS) {
		page.Styles = append(page.Styles, canvasCSS)
	}
	s.d.Render.Page(w, r, http.StatusOK, "board/board", page)
}

// ticket handles POST /api/boards/{id}/ticket: a short-lived (tickets.TTL) ticket for the
// board's socket.
func (s *Service) ticket(w http.ResponseWriter, r *http.Request) {
	role, b, ok := s.resolve(w, r)
	if !ok {
		return
	}
	p := auth.FromContext(r.Context())
	var (
		user   UserJSON
		claims tickets.Claims
	)
	switch {
	case b.Guest():
		// A view-link viewer (anonymous, or signed in with no role of their
		// own): the ticket names the link, so revoking it kicks them, and
		// the socket closes when the link expires.
		user = guestJSON
		claims = tickets.Claims{B: b.ID, L: b.LinkID, R: string(access.Viewer), N: user.Name, C: user.Color}
		if !b.LinkExpires.IsZero() {
			claims.SE = b.LinkExpires.Unix()
		}
	case p != nil:
		user = s.userJSON(r, p)
		claims = tickets.Claims{B: b.ID, U: p.UserID, R: string(role), N: user.Name, C: user.Color, A: user.Avatar}
		if !b.RoleExpires.IsZero() {
			// The role rests on an edit link that expires: the socket closes
			// then (4010), and the next ticket carries what is left.
			claims.SE = b.RoleExpires.Unix()
		}
	default:
		s.d.Errors.Unauthenticated(w, r)
		return
	}
	// Per principal: a signed-in user across sessions, a guest per link and
	// address (so one guest cannot use up a shared link for everyone).
	key := "link:" + b.LinkID + "|" + clientip.LimitKey(clientip.From(r.Context()))
	if p != nil {
		key = "user:" + p.UserID
	}
	if ok, wait := s.tickets.Allow(key); !ok {
		w.Header().Set("Retry-After", fmt.Sprint(int(wait.Seconds())+1))
		s.d.Errors.Error(w, r, http.StatusTooManyRequests, "Too many connection attempts. Try again in a moment.")
		return
	}
	tok, _, err := tickets.Mint(s.d.TicketKey, claims, s.d.Now())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	web.JSON(w, http.StatusOK, map[string]any{"ticket": tok, "ws": "/ws/" + b.ID, "role": string(role), "user": user})
}

// projectOwner requires owner on the project in the path.
func (s *Service) projectOwner(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := r.PathValue("p")
	role, err := s.d.Access.ProjectRole(r.Context(), auth.FromContext(r.Context()), id)
	switch {
	case errors.Is(err, access.ErrNotFound):
		s.d.Errors.NotFound(w, r)
		return "", false
	case err != nil:
		s.serverError(w, r, err)
		return "", false
	case !role.AtLeast(access.Owner):
		s.d.Errors.Error(w, r, http.StatusForbidden, "Only the project's owners can change it.")
		return "", false
	}
	return id, true
}

// boardOwner requires owner on the board in the path.
func (s *Service) boardOwner(w http.ResponseWriter, r *http.Request) (*access.Board, bool) {
	role, b, err := s.d.Access.ResolveBoard(r.Context(), auth.FromContext(r.Context()), nil, r.PathValue("id"))
	switch {
	case errors.Is(err, access.ErrNotFound):
		s.d.Errors.NotFound(w, r)
		return nil, false
	case err != nil:
		s.serverError(w, r, err)
		return nil, false
	case role == access.None:
		s.d.Errors.Error(w, r, http.StatusForbidden, "You don't have access to this board.")
		return nil, false
	case !role.AtLeast(access.Owner):
		s.d.Errors.Error(w, r, http.StatusForbidden, "Only the board's owners can change it.")
		return nil, false
	}
	return b, true
}

func (s *Service) cleanName(w http.ResponseWriter, r *http.Request) (string, bool) {
	raw, err := nameFrom(r)
	if err != nil {
		s.fail(w, r, err)
		return "", false
	}
	name, err := CleanName(raw)
	if err != nil {
		s.d.Errors.Error(w, r, http.StatusUnprocessableEntity, err.Error())
		return "", false
	}
	return name, true
}

func (s *Service) storeFail(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, ErrGone) {
		s.d.Errors.NotFound(w, r)
		return
	}
	s.serverError(w, r, err)
}

// renameProject handles PATCH /api/projects/{p} {"name"} (owner).
func (s *Service) renameProject(w http.ResponseWriter, r *http.Request) {
	id, ok := s.projectOwner(w, r)
	if !ok {
		return
	}
	name, ok := s.cleanName(w, r)
	if !ok {
		return
	}
	if err := s.store.RenameProject(r.Context(), id, name, accounts.Actor(r)); err != nil {
		s.storeFail(w, r, err)
		return
	}
	web.JSON(w, http.StatusOK, map[string]any{"id": id, "name": name})
}

// archiveProject handles POST /api/projects/{p}/archive (owner): the project
// and its boards stop resolving, and every socket on them is closed.
func (s *Service) archiveProject(w http.ResponseWriter, r *http.Request) {
	id, ok := s.projectOwner(w, r)
	if !ok {
		return
	}
	boards, err := s.store.ArchiveProject(r.Context(), id, accounts.Actor(r))
	if err != nil {
		s.storeFail(w, r, err)
		return
	}
	s.d.Kick.Project(r.Context(), boards)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

// renameBoard handles PATCH /api/boards/{id} {"name"} (owner).
func (s *Service) renameBoard(w http.ResponseWriter, r *http.Request) {
	b, ok := s.boardOwner(w, r)
	if !ok {
		return
	}
	name, ok := s.cleanName(w, r)
	if !ok {
		return
	}
	if err := s.store.RenameBoard(r.Context(), b.ID, name, accounts.Actor(r)); err != nil {
		s.storeFail(w, r, err)
		return
	}
	web.JSON(w, http.StatusOK, map[string]any{"id": b.ID, "projectId": b.ProjectID, "name": name})
}

// deleteBoard handles DELETE /api/boards/{id} (owner): a soft delete, and
// every socket on the board is closed.
func (s *Service) deleteBoard(w http.ResponseWriter, r *http.Request) {
	b, ok := s.boardOwner(w, r)
	if !ok {
		return
	}
	if err := s.store.DeleteBoard(r.Context(), b.ID, accounts.Actor(r)); err != nil {
		s.storeFail(w, r, err)
		return
	}
	s.d.Kick.Board(r.Context(), b.ID)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

// deleteProject handles DELETE /api/projects/{p} {"name"}: the project's
// owners delete a live project, and its owner or a site admin an archived
// one (the same people who may restore it; anyone else gets 404 for an
// archived project, which they can't see). The body must name the project,
// as the confirm dialog asks. Every board in it goes with it, its sockets
// close with 4004, and its share links stop working.
func (s *Service) deleteProject(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p := auth.FromContext(ctx)
	id := r.PathValue("p")
	owner, archived, err := s.store.ProjectState(ctx, id)
	if err != nil {
		s.storeFail(w, r, err)
		return
	}
	if archived {
		if !p.IsAdmin() && p.UserID != owner {
			s.d.Errors.NotFound(w, r)
			return
		}
	} else if _, ok := s.projectOwner(w, r); !ok {
		return
	}
	name, err := nameFrom(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var current string
	if err := s.d.DB.R.QueryRowContext(ctx, `SELECT name FROM projects WHERE id = ?`, id).Scan(&current); err != nil {
		s.serverError(w, r, err)
		return
	}
	if name != current {
		s.d.Errors.Error(w, r, http.StatusUnprocessableEntity, "Type the project's name to delete it.")
		return
	}
	boards, err := s.store.DeleteProject(ctx, id, accounts.Actor(r))
	if err != nil {
		s.storeFail(w, r, err)
		return
	}
	s.d.Kick.Gone(ctx, boards)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}
