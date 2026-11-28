// Package share is board and project sharing: members with explicit roles,
// view and edit links, the /s/{token} redemption route, and the kicks that
// tell the sync sidecar when someone's access changed (docs/contracts.md,
// "Share links" and "Members and links API").
package share

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Battleroid/loom/internal/access"
	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/clientip"
	"github.com/Battleroid/loom/internal/db"
	"github.com/Battleroid/loom/internal/ids"
	"github.com/Battleroid/loom/internal/mail"
	"github.com/Battleroid/loom/internal/ratelimit"
	"github.com/Battleroid/loom/internal/web"
)

// Limits.
const (
	MaxLinkLife  = 365 * 24 * time.Hour
	maxLabel     = 80
	directoryMax = 50

	// MemberLookups is how many member lookups (adding someone by username or
	// email, or setting a role for someone not yet listed) one user may make
	// per hour: enough to share with a household, too few to map addresses
	// or user ids to people.
	MemberLookups = 30
)

// Deps are the service's dependencies.
type Deps struct {
	DB     *db.DB
	Log    *slog.Logger
	Render *web.Renderer
	Errors *web.ErrorPages
	Access *access.Resolver // with UseViewCookie done
	Sync   Sidecar          // nil: no kicks
	Origin string           // LOOM_PUBLIC_URL origin, for link URLs
	Mail   mail.Sender      // nil: mail.Disabled (no email options)
}

// Service is the sharing feature.
type Service struct {
	d       Deps
	store   *Store
	kick    *Kicker
	lookup  *ratelimit.Limiter // /s/ misses per client address
	members *ratelimit.Limiter // member lookups per user (MemberLookups an hour)
	mails   *ratelimit.Limiter // share emails per user (MailPerHour an hour)
	now     func() time.Time
}

// New builds the service.
func New(d Deps) *Service {
	st := NewStore(d.DB)
	return &Service{
		d: d, store: st, now: time.Now,
		kick:    NewKicker(d.Sync, d.Access, st, d.Log),
		lookup:  ratelimit.New(30, time.Minute, 30),
		members: ratelimit.New(MemberLookups, time.Hour, MemberLookups),
		mails:   ratelimit.New(MailPerHour, time.Hour, MailPerHour),
	}
}

// Store returns the member and link store.
func (s *Service) Store() *Store { return s.store }

// Kicker returns the sidecar notifier, for boards and admin.
func (s *Service) Kicker() *Kicker { return s.kick }

// Register adds the routes. Member and link management needs owner on the
// board or project; the handlers check it (ownerOf, projectOwner).
func (s *Service) Register(r *web.Router) {
	r.HandleFunc("GET /s/{token}", s.redeem, web.Public(), web.Redact())
	r.HandleFunc("POST /s/{token}", s.join, web.Public(), web.Redact())

	r.HandleFunc("GET /api/boards/{id}/members", s.boardMembers, web.SignedIn())
	r.HandleFunc("POST /api/boards/{id}/members", s.addBoardMember, web.SignedIn())
	r.HandleFunc("PUT /api/boards/{id}/members/{user}", s.setBoardMember, web.SignedIn())
	r.HandleFunc("DELETE /api/boards/{id}/members/{user}", s.removeBoardMember, web.SignedIn())
	r.HandleFunc("GET /api/boards/{id}/links", s.links, web.SignedIn())
	r.HandleFunc("POST /api/boards/{id}/links", s.createLink, web.SignedIn())
	r.HandleFunc("DELETE /api/boards/{id}/links/{link}", s.revokeLink, web.SignedIn())
	r.HandleFunc("POST /api/boards/{id}/links/{link}/email", s.emailLink, web.SignedIn())

	r.HandleFunc("GET /api/projects/{p}/members", s.projectMembers, web.SignedIn())
	r.HandleFunc("POST /api/projects/{p}/members", s.addProjectMember, web.SignedIn())
	r.HandleFunc("PUT /api/projects/{p}/members/{user}", s.setProjectMember, web.SignedIn())
	r.HandleFunc("DELETE /api/projects/{p}/members/{user}", s.removeProjectMember, web.SignedIn())

	r.HandleFunc("GET /api/users", s.directory, web.SignedIn())
}

func (s *Service) serverError(w http.ResponseWriter, r *http.Request, err error) {
	s.d.Log.ErrorContext(r.Context(), "share", "route", r.Pattern, "err", err)
	s.d.Errors.Error(w, r, http.StatusInternalServerError, "Something went wrong.")
}

func (s *Service) fail(w http.ResponseWriter, r *http.Request, err error) {
	var ae *web.APIError
	switch {
	case errors.As(err, &ae):
		s.d.Errors.Error(w, r, ae.Status, ae.Msg)
	case errors.Is(err, access.ErrNotFound):
		s.d.Errors.NotFound(w, r)
	case errors.Is(err, ErrNoUser):
		s.d.Errors.Error(w, r, http.StatusNotFound, "No active user has that name or email.")
	case errors.Is(err, ErrNoLink):
		s.d.Errors.Error(w, r, http.StatusNotFound, "No such link.")
	case errors.Is(err, ErrNotAMember):
		s.d.Errors.Error(w, r, http.StatusNotFound, "They have no role here to remove.")
	case errors.Is(err, ErrIsOwner):
		s.d.Errors.Error(w, r, http.StatusConflict, "They own the project; their role can't be changed here.")
	default:
		s.serverError(w, r, err)
	}
}

// ownerOf resolves the board in the path and requires owner. It answers
// the request itself (404, 403) when that fails.
func (s *Service) ownerOf(w http.ResponseWriter, r *http.Request) (*access.Board, bool) {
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
		s.d.Errors.Error(w, r, http.StatusForbidden, "Only the board's owners can share it.")
		return nil, false
	}
	return b, true
}

// projectOwner resolves the project in the path and requires owner.
func (s *Service) projectOwner(w http.ResponseWriter, r *http.Request) (*Project, bool) {
	id := r.PathValue("p")
	role, err := s.d.Access.ProjectRole(r.Context(), auth.FromContext(r.Context()), id)
	switch {
	case errors.Is(err, access.ErrNotFound):
		s.d.Errors.NotFound(w, r)
		return nil, false
	case err != nil:
		s.serverError(w, r, err)
		return nil, false
	case !role.AtLeast(access.Owner):
		s.d.Errors.Error(w, r, http.StatusForbidden, "Only the project's owners can manage its members.")
		return nil, false
	}
	p, err := s.store.ProjectByID(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return nil, false
	}
	return p, true
}

// --- /s/{token} -----------------------------------------------------------

func (s *Service) deadLink(w http.ResponseWriter, r *http.Request) {
	s.d.Errors.Error(w, r, http.StatusNotFound, "This share link doesn't work. It may have expired or been revoked.")
}

// redeem handles GET /s/{token}. A view link adds a grant to the loom_view
// cookie (signed in or not) and goes to the board: it grants nothing that
// outlives the link. An edit link needs a session and only asks: the page
// says which board and project it joins, and the CSRF-protected POST does
// it, so a crafted link can never add someone to a board on its own.
//
// Opened without a session, an edit link says why it needs one
// (signInPage) instead of sending someone who may have no account to a
// bare sign-in form. Once a person has a role of their own on the board,
// their view grant for it is dropped: it would only ever be ignored.
func (s *Service) redeem(w http.ResponseWriter, r *http.Request) { s.redeemLink(w, r, false) }

// join handles POST /s/{token}: the Join button of an edit link's page.
func (s *Service) join(w http.ResponseWriter, r *http.Request) { s.redeemLink(w, r, true) }

func (s *Service) redeemLink(w http.ResponseWriter, r *http.Request, confirmed bool) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	// Only misses count: a token is 256 bits, so the limit is against
	// guessing, and a live link opened by many people behind one address
	// (or one proxy) never runs out.
	key := clientip.LimitKey(clientip.From(r.Context()))
	if ok, wait := s.lookup.Allow(key); !ok {
		h.Set("Retry-After", fmt.Sprint(int(wait.Seconds())+1))
		s.d.Errors.Error(w, r, http.StatusTooManyRequests, "Too many link lookups. Try again in a minute.")
		return
	}
	ctx := r.Context()
	token := r.PathValue("token")
	l, err := s.store.LinkByToken(ctx, token)
	if errors.Is(err, ErrNoLink) {
		s.deadLink(w, r)
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.lookup.Refund(key)
	p := auth.FromContext(ctx)
	switch l.Kind {
	case KindView:
		if p != nil {
			// A member opening a view link goes on as themselves.
			role, err := s.d.Access.Resolve(ctx, p, nil, l.BoardID)
			if err != nil && !errors.Is(err, access.ErrNotFound) {
				s.serverError(w, r, err)
				return
			}
			if role.AtLeast(access.Viewer) {
				s.dropViewGrant(w, r, l.BoardID)
				break
			}
		}
		v := access.ViewLink{LinkID: l.ID, BoardID: l.BoardID}
		if l.ExpiresAt != nil {
			v.Expires = *l.ExpiresAt
		}
		vc := s.d.Access.ViewCookie()
		if vc == nil {
			s.serverError(w, r, errors.New("view cookie not configured"))
			return
		}
		if err := vc.Add(w, r, v); err != nil {
			s.serverError(w, r, err)
			return
		}
	case KindEdit:
		if p == nil {
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				s.d.Errors.Unauthenticated(w, r) // a Join without a session: 401
				return
			}
			s.signInPage(w, r, l, token)
			return
		}
		pair := []Pair{{l.BoardID, p.UserID}}
		before := s.kick.Snapshot(ctx, pair)
		if !before[pair[0]].AtLeast(access.Editor) {
			if !confirmed {
				s.joinPage(w, r, l, token)
				return
			}
			if err := s.store.RedeemEdit(ctx, l, p.UserID, accounts.Actor(r)); err != nil {
				if errors.Is(err, ErrNoLink) { // revoked or expired since the lookup
					s.deadLink(w, r)
					return
				}
				s.serverError(w, r, err)
				return
			}
			s.kick.Changed(ctx, before) // an open viewer socket reconnects as editor
		}
		s.dropViewGrant(w, r, l.BoardID) // an editor now: a guest grant is stale
	}
	if err := s.store.TouchLink(ctx, l.ID); err != nil {
		s.d.Log.WarnContext(ctx, "touch link", "err", err)
	}
	http.Redirect(w, r, "/b/"+l.BoardID, http.StatusSeeOther)
}

// dropViewGrant removes the request's loom_view grant for boardID, if it
// holds one.
func (s *Service) dropViewGrant(w http.ResponseWriter, r *http.Request, boardID string) {
	if vc := s.d.Access.ViewCookie(); vc != nil {
		if err := vc.Remove(w, r, boardID); err != nil {
			s.d.Log.WarnContext(r.Context(), "drop view grant", "err", err)
		}
	}
}

// signInPath is where an edit link page's Sign in button goes: the sign-in
// form, which comes back to the link (and its Join page) afterwards.
func signInPath(token string) string { return "/login?next=" + url.QueryEscape("/s/"+token) }

// signInPage answers an edit link opened without a session. The person may
// have no account at all (edit links often go to people who first had a
// view link), and loom has no sign-up, so a bare sign-in form is a dead end
// they land on every time they try the link. The page says what the link is
// for, offers Sign in (back here afterwards), says whom to ask for an
// account, and leads back to the board when the browser holds a working
// view grant for it.
func (s *Service) signInPage(w http.ResponseWriter, r *http.Request, l *Link, token string) {
	ctx := r.Context()
	var board, project, owner string
	if err := s.d.DB.R.QueryRowContext(ctx, `SELECT b.name, p.name, coalesce(nullif(u.display_name, ''), u.username)
		FROM boards b JOIN projects p ON p.id = b.project_id JOIN users u ON u.id = p.owner_id WHERE b.id = ?`,
		l.BoardID).Scan(&board, &project, &owner); err != nil {
		s.serverError(w, r, err)
		return
	}
	view := ""
	if g := s.d.Access.ViewLinkFor(r, l.BoardID); g != nil {
		role, err := s.d.Access.Resolve(ctx, nil, g, l.BoardID)
		if err != nil && !errors.Is(err, access.ErrNotFound) {
			s.serverError(w, r, err)
			return
		}
		if role.AtLeast(access.Viewer) {
			view = "/b/" + l.BoardID
		}
	}
	s.d.Render.Page(w, r, http.StatusOK, "auth/join", web.Page{Title: "Edit " + board, NoReferrer: true, Data: map[string]any{
		"Board": board, "Project": project, "Owner": owner, "SignIn": signInPath(token), "View": view,
	}})
}

// joinPage asks a signed-in user whether to join the edit link's board.
func (s *Service) joinPage(w http.ResponseWriter, r *http.Request, l *Link, token string) {
	var board, project string
	if err := s.d.DB.R.QueryRowContext(r.Context(), `SELECT b.name, p.name FROM boards b JOIN projects p ON p.id = b.project_id WHERE b.id = ?`,
		l.BoardID).Scan(&board, &project); err != nil {
		s.serverError(w, r, err)
		return
	}
	s.d.Render.Page(w, r, http.StatusOK, "auth/join", web.Page{Title: "Join " + board, NoReferrer: true, Data: map[string]any{
		"Board": board, "Project": project, "Action": "/s/" + token, "Label": l.Label,
	}})
}

// --- board members ----------------------------------------------------------

func (s *Service) sendBoardMembers(w http.ResponseWriter, r *http.Request, b *access.Board, status int, notifyErr string) {
	ms, err := s.store.BoardMembers(r.Context(), b)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	out := map[string]any{"members": ms, "mail": s.MailEnabled()}
	if notifyErr != "" {
		out["notifyError"] = notifyErr
	}
	web.JSON(w, status, out)
}

// boardMembers handles GET /api/boards/{id}/members.
func (s *Service) boardMembers(w http.ResponseWriter, r *http.Request) {
	b, ok := s.ownerOf(w, r)
	if !ok {
		return
	}
	s.sendBoardMembers(w, r, b, http.StatusOK, "")
}

type memberIn struct {
	User string `json:"user"` // POST: username or email
	Role string `json:"role"`
	// Notify (POST on a board only) emails the person they were added, when
	// mail is on and they have an address.
	Notify bool `json:"notify"`
}

func readMember(r *http.Request, needUser bool) (memberIn, access.Role, error) {
	var in memberIn
	if err := web.DecodeJSON(r, &in); err != nil {
		return in, access.None, err
	}
	role := access.ParseRole(in.Role)
	if role == access.None {
		return in, access.None, web.Errorf(http.StatusUnprocessableEntity, "Role must be viewer, editor or owner.")
	}
	if needUser && strings.TrimSpace(in.User) == "" {
		return in, access.None, web.Errorf(http.StatusUnprocessableEntity, "Name a user by username or email.")
	}
	return in, role, nil
}

// memberLookup takes one of the caller's member lookups, or answers 429.
// Finding someone by name or address, or giving a role to someone who has
// none here, tells the caller who that is (the answer lists them), so it is
// limited per user: enough to share with a household, too few to map
// addresses or the user ids guests see to people. Site admins are exempt:
// /api/admin/users already shows them every account.
func (s *Service) memberLookup(w http.ResponseWriter, r *http.Request) bool {
	p := auth.FromContext(r.Context())
	if p.IsAdmin() {
		return true // admins see every account in /api/admin/users anyway
	}
	ok, wait := s.members.Allow("members:" + p.UserID)
	if !ok {
		w.Header().Set("Retry-After", fmt.Sprint(int(wait.Seconds())+1))
		s.d.Errors.Error(w, r, http.StatusTooManyRequests, "Too many people looked up. Try again in "+waitWords(wait)+".")
	}
	return ok
}

func waitWords(d time.Duration) string {
	if d < time.Minute {
		return "a minute"
	}
	return fmt.Sprintf("%d minutes", int(d.Minutes())+1)
}

// listed reports whether uid is among ms.
func listed(ms []Member, uid string) bool {
	for _, m := range ms {
		if m.ID == uid {
			return true
		}
	}
	return false
}

// changeBoardMember applies one change for userID on b and kicks if their
// effective role moved.
func (s *Service) changeBoardMember(w http.ResponseWriter, r *http.Request, b *access.Board, userID string, status int, change func() error, after ...func() string) {
	if userID == b.OwnerID {
		s.fail(w, r, ErrIsOwner)
		return
	}
	ctx := r.Context()
	before := s.kick.Snapshot(ctx, []Pair{{b.ID, userID}})
	if err := change(); err != nil {
		s.fail(w, r, err)
		return
	}
	s.kick.Changed(ctx, before)
	notifyErr := ""
	for _, f := range after {
		notifyErr = f()
	}
	s.sendBoardMembers(w, r, b, status, notifyErr)
}

// addBoardMember handles POST /api/boards/{id}/members {"user","role"}.
func (s *Service) addBoardMember(w http.ResponseWriter, r *http.Request) {
	b, ok := s.ownerOf(w, r)
	if !ok {
		return
	}
	in, role, err := readMember(r, true)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !s.memberLookup(w, r) {
		return
	}
	u, err := s.store.FindUser(r.Context(), in.User)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.changeBoardMember(w, r, b, u.ID, http.StatusCreated, func() error {
		return s.store.SetBoardMember(r.Context(), b.ID, u.ID, role, accounts.Actor(r))
	}, func() string {
		if !in.Notify {
			return ""
		}
		return s.notifyMember(r, b, u.ID, role)
	})
}

func pathUser(w http.ResponseWriter, r *http.Request, errs *web.ErrorPages) (string, bool) {
	id := r.PathValue("user")
	if !ids.Valid(id) {
		errs.Error(w, r, http.StatusNotFound, "No such user.")
		return "", false
	}
	return id, true
}

// setBoardMember handles PUT /api/boards/{id}/members/{user} {"role"}.
func (s *Service) setBoardMember(w http.ResponseWriter, r *http.Request) {
	b, ok := s.ownerOf(w, r)
	if !ok {
		return
	}
	uid, ok := pathUser(w, r, s.d.Errors)
	if !ok {
		return
	}
	_, role, err := readMember(r, false)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if ms, err := s.store.BoardMembers(r.Context(), b); err != nil {
		s.serverError(w, r, err)
		return
	} else if !listed(ms, uid) && !s.memberLookup(w, r) {
		return
	}
	s.changeBoardMember(w, r, b, uid, http.StatusOK, func() error {
		if err := s.userExists(r, uid); err != nil {
			return err
		}
		return s.store.SetBoardMember(r.Context(), b.ID, uid, role, accounts.Actor(r))
	})
}

func (s *Service) userExists(r *http.Request, uid string) error {
	var n int
	if err := s.d.DB.R.QueryRowContext(r.Context(), `SELECT count(*) FROM users WHERE id = ? AND status = 'active'`, uid).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrNoUser
	}
	return nil
}

// removeBoardMember handles DELETE /api/boards/{id}/members/{user}.
func (s *Service) removeBoardMember(w http.ResponseWriter, r *http.Request) {
	b, ok := s.ownerOf(w, r)
	if !ok {
		return
	}
	uid, ok := pathUser(w, r, s.d.Errors)
	if !ok {
		return
	}
	s.changeBoardMember(w, r, b, uid, http.StatusOK, func() error {
		return s.store.RemoveBoardMember(r.Context(), b.ID, uid, accounts.Actor(r))
	})
}

// --- links ----------------------------------------------------------------

func (s *Service) linkURL(token string) string { return s.d.Origin + "/s/" + token }

// links handles GET /api/boards/{id}/links: the links that are not revoked.
func (s *Service) links(w http.ResponseWriter, r *http.Request) {
	b, ok := s.ownerOf(w, r)
	if !ok {
		return
	}
	ls, err := s.store.Links(r.Context(), b.ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	web.JSON(w, http.StatusOK, map[string]any{"links": ls, "mail": s.MailEnabled()})
}

// createLink handles POST /api/boards/{id}/links
// {"kind":"view|edit","label":"…","expiresIn":seconds (0 never)}. The
// answer carries the URL with the token, once.
func (s *Service) createLink(w http.ResponseWriter, r *http.Request) {
	b, ok := s.ownerOf(w, r)
	if !ok {
		return
	}
	var in struct {
		Kind      string `json:"kind"`
		Label     string `json:"label"`
		ExpiresIn int64  `json:"expiresIn"`
	}
	if err := web.DecodeJSON(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	if in.Kind != KindView && in.Kind != KindEdit {
		s.d.Errors.Error(w, r, http.StatusUnprocessableEntity, "Kind must be view or edit.")
		return
	}
	label := strings.Join(strings.Fields(in.Label), " ")
	if len([]rune(label)) > maxLabel {
		s.d.Errors.Error(w, r, http.StatusUnprocessableEntity, "Labels are at most 80 characters.")
		return
	}
	life := time.Duration(in.ExpiresIn) * time.Second
	if in.ExpiresIn < 0 || life > MaxLinkLife {
		s.d.Errors.Error(w, r, http.StatusUnprocessableEntity, "Links expire within a year, or never.")
		return
	}
	var exp *time.Time
	if life > 0 {
		t := s.now().Add(life)
		exp = &t
	}
	l, token, err := s.store.CreateLink(r.Context(), b.ID, in.Kind, label, exp, accounts.Actor(r))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	web.JSON(w, http.StatusCreated, map[string]any{"link": l, "url": s.linkURL(token)})
}

// revokeLink handles DELETE /api/boards/{id}/links/{link}: anonymous
// viewers through it are kicked, and members who joined through it lose
// that role.
func (s *Service) revokeLink(w http.ResponseWriter, r *http.Request) {
	b, ok := s.ownerOf(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	linkID := r.PathValue("link")
	if !ids.Valid(linkID) {
		s.fail(w, r, ErrNoLink)
		return
	}
	// Who joined through it, so their sockets learn their new role.
	members, err := s.store.strings(ctx, `SELECT user_id FROM board_members WHERE via_link_id = ? AND board_id = ?`, linkID, b.ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	before := s.kick.Snapshot(ctx, Pairs([]string{b.ID}, members))
	if _, err := s.store.RevokeLink(ctx, b.ID, linkID, accounts.Actor(r)); err != nil {
		s.fail(w, r, err)
		return
	}
	s.kick.Link(ctx, b.ID, linkID)
	s.kick.Changed(ctx, before)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

// --- project members --------------------------------------------------------

func (s *Service) sendProjectMembers(w http.ResponseWriter, r *http.Request, p *Project, status int) {
	ms, err := s.store.ProjectMembers(r.Context(), p)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	web.JSON(w, status, map[string]any{"members": ms})
}

// projectMembers handles GET /api/projects/{p}/members.
func (s *Service) projectMembers(w http.ResponseWriter, r *http.Request) {
	p, ok := s.projectOwner(w, r)
	if !ok {
		return
	}
	s.sendProjectMembers(w, r, p, http.StatusOK)
}

func (s *Service) changeProjectMember(w http.ResponseWriter, r *http.Request, p *Project, userID string, status int, change func() error) {
	if userID == p.OwnerID {
		s.fail(w, r, ErrIsOwner)
		return
	}
	ctx := r.Context()
	boards, err := s.store.ProjectBoards(ctx, p.ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	before := s.kick.Snapshot(ctx, Pairs(boards, []string{userID}))
	if err := change(); err != nil {
		s.fail(w, r, err)
		return
	}
	s.kick.Changed(ctx, before)
	s.sendProjectMembers(w, r, p, status)
}

// addProjectMember handles POST /api/projects/{p}/members {"user","role"}.
func (s *Service) addProjectMember(w http.ResponseWriter, r *http.Request) {
	p, ok := s.projectOwner(w, r)
	if !ok {
		return
	}
	in, role, err := readMember(r, true)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !s.memberLookup(w, r) {
		return
	}
	u, err := s.store.FindUser(r.Context(), in.User)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.changeProjectMember(w, r, p, u.ID, http.StatusCreated, func() error {
		return s.store.SetProjectMember(r.Context(), p.ID, u.ID, role, accounts.Actor(r))
	})
}

// setProjectMember handles PUT /api/projects/{p}/members/{user} {"role"}.
func (s *Service) setProjectMember(w http.ResponseWriter, r *http.Request) {
	p, ok := s.projectOwner(w, r)
	if !ok {
		return
	}
	uid, ok := pathUser(w, r, s.d.Errors)
	if !ok {
		return
	}
	_, role, err := readMember(r, false)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if ms, err := s.store.ProjectMembers(r.Context(), p); err != nil {
		s.serverError(w, r, err)
		return
	} else if !listed(ms, uid) && !s.memberLookup(w, r) {
		return
	}
	s.changeProjectMember(w, r, p, uid, http.StatusOK, func() error {
		if err := s.userExists(r, uid); err != nil {
			return err
		}
		return s.store.SetProjectMember(r.Context(), p.ID, uid, role, accounts.Actor(r))
	})
}

// removeProjectMember handles DELETE /api/projects/{p}/members/{user}.
func (s *Service) removeProjectMember(w http.ResponseWriter, r *http.Request) {
	p, ok := s.projectOwner(w, r)
	if !ok {
		return
	}
	uid, ok := pathUser(w, r, s.d.Errors)
	if !ok {
		return
	}
	s.changeProjectMember(w, r, p, uid, http.StatusOK, func() error {
		return s.store.RemoveProjectMember(r.Context(), p.ID, uid, accounts.Actor(r))
	})
}

// --- directory ----------------------------------------------------------------

// directory handles GET /api/users?q=: active users for the member picker:
// username and display name, never emails. Only site admins also get ids:
// guests see authors by id on boards, and anyone can own a project, so an
// id here would map those ids to people.
func (s *Service) directory(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if len(q) > 64 {
		q = q[:64]
	}
	us, err := s.store.Directory(r.Context(), q, directoryMax)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if auth.FromContext(r.Context()).IsAdmin() {
		web.JSON(w, http.StatusOK, map[string]any{"users": us})
		return
	}
	type entry struct {
		Username string `json:"username"`
		Name     string `json:"name"`
	}
	out := make([]entry, len(us))
	for i, u := range us {
		out[i] = entry{u.Username, u.Name}
	}
	web.JSON(w, http.StatusOK, map[string]any{"users": out})
}

// ExpirySweep is how often expired edit links are applied. Access already
// ignores them for new tickets; the sweep rewrites the rows and closes the
// sockets of the people who lose a role.
const ExpirySweep = time.Minute

// Run applies expired edit links every ExpirySweep until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(ExpirySweep)
	defer t.Stop()
	for {
		s.SweepExpired(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// SweepExpired applies every expired edit link once and kicks the people
// it changed.
func (s *Service) SweepExpired(ctx context.Context) {
	pairs, err := s.store.ExpireEditLinks(ctx)
	if err != nil {
		s.d.Log.ErrorContext(ctx, "edit link expiry", "err", err)
		return
	}
	if len(pairs) > 0 {
		s.d.Log.InfoContext(ctx, "edit links expired", "members", len(pairs))
		s.kick.Expired(ctx, pairs)
	}
}
