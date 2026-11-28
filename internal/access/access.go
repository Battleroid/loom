// Package access decides what a caller may do on a board.
//
// Resolve takes both kinds of caller loom has: a signed-in Principal and an
// anonymous ViewLink (a grant from the loom_view cookie, see cookie.go).
//
// A caller's role on a board is the highest of:
//
//  1. owner, for a site admin;
//  2. owner, for the project's owner;
//  3. their project_members role;
//  4. their board_members role (an explicit role, or editor from an edit
//     link they redeemed, until that link expires or is revoked);
//  5. viewer, from a view link: only when 1-4 grant nothing. The
//     share_links row must belong to this board, be a view link, and be
//     neither revoked nor expired.
//
// A deleted board, or a board in an archived project, is ErrNotFound.
//
// Callers never compare role strings themselves: they use Role.AtLeast, so
// a new rule changes nothing at the call sites.
package access

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/db"
)

// Role is a board role. The zero value is no access.
type Role string

// Board roles, lowest first.
const (
	None   Role = ""
	Viewer Role = "viewer"
	Editor Role = "editor"
	Owner  Role = "owner"
)

func (r Role) rank() int {
	switch r {
	case Viewer:
		return 1
	case Editor:
		return 2
	case Owner:
		return 3
	}
	return 0
}

// AtLeast reports whether r grants at least min. None grants nothing.
func (r Role) AtLeast(min Role) bool { return r != None && r.rank() >= min.rank() }

// Max returns the higher of r and o.
func (r Role) Max(o Role) Role {
	if o.rank() > r.rank() {
		return o
	}
	return r
}

// ParseRole reads "viewer", "editor" or "owner"; anything else is None.
func ParseRole(s string) Role {
	switch r := Role(s); r {
	case Viewer, Editor, Owner:
		return r
	}
	return None
}

// ViewLink is an anonymous viewer's share-link grant, as read from the
// loom_view cookie.
type ViewLink struct {
	LinkID  string
	BoardID string    // the board the grant was issued for
	Expires time.Time // as stored in the cookie; the row is authoritative
}

// ErrNotFound means the board does not exist, is deleted, or its project is
// archived.
var ErrNotFound = errors.New("access: board not found")

// Board is what Resolve read about the board, for callers that render it.
type Board struct {
	ID          string
	Name        string
	ProjectID   string
	ProjectName string
	OwnerID     string // the project owner

	// Set when the role comes only from a view link: the caller is a guest
	// on this board (tickets carry l, and se is bounded by LinkExpires).
	LinkID      string
	LinkExpires time.Time // zero: the link does not expire

	// Set when a signed-in caller's role rests on an edit link that
	// expires: the role drops at this time, so tickets end (se) there.
	RoleExpires time.Time
}

// Guest reports whether the caller's role came only from a view link.
func (b *Board) Guest() bool { return b != nil && b.LinkID != "" }

// Resolver answers board-role questions from the database.
type Resolver struct {
	db     *db.DB
	now    func() time.Time
	cookie *ViewCookie
}

// New returns a resolver on d.
func New(d *db.DB) *Resolver { return &Resolver{db: d, now: time.Now} }

// UseViewCookie makes ResolveRequest read the loom_view cookie, sealed with
// secret (LOOM_SECRET_KEY). secure sets the cookie's Secure flag.
func (rs *Resolver) UseViewCookie(secret []byte, secure bool) error {
	c, err := NewViewCookie(secret, secure)
	if err != nil {
		return err
	}
	rs.cookie = c
	return nil
}

// ViewCookie returns the cookie codec (nil until UseViewCookie).
func (rs *Resolver) ViewCookie() *ViewCookie { return rs.cookie }

// WithClock replaces the clock (tests).
func (rs *Resolver) WithClock(now func() time.Time) *Resolver { rs.now = now; return rs }

// ViewLinkFor returns the request's view-link grant for boardID, or nil.
// Media (M4) and unfurl (M5) routes that know their board call this, or
// ResolveRequest.
func (rs *Resolver) ViewLinkFor(r *http.Request, boardID string) *ViewLink {
	if rs.cookie == nil {
		return nil
	}
	return rs.cookie.Grant(r, boardID)
}

// ResolveRequest resolves the request's caller (session principal and view
// cookie) on boardID.
func (rs *Resolver) ResolveRequest(r *http.Request, boardID string) (Role, *Board, error) {
	return rs.ResolveBoard(r.Context(), auth.FromContext(r.Context()), rs.ViewLinkFor(r, boardID), boardID)
}

// Resolve returns the caller's role on boardID, or ErrNotFound for an
// unknown or deleted board. p and v may both be nil (no role).
func (rs *Resolver) Resolve(ctx context.Context, p *auth.Principal, v *ViewLink, boardID string) (Role, error) {
	role, _, err := rs.ResolveBoard(ctx, p, v, boardID)
	return role, err
}

// ResolveBoard is Resolve that also returns the board it read.
func (rs *Resolver) ResolveBoard(ctx context.Context, p *auth.Principal, v *ViewLink, boardID string) (Role, *Board, error) {
	b := &Board{ID: boardID}
	err := rs.db.R.QueryRowContext(ctx, `SELECT b.name, p.id, p.name, p.owner_id FROM boards b JOIN projects p ON p.id = b.project_id
		WHERE b.id = ? AND b.deleted_at IS NULL AND p.archived_at IS NULL`, boardID).Scan(&b.Name, &b.ProjectID, &b.ProjectName, &b.OwnerID)
	if errors.Is(err, sql.ErrNoRows) {
		return None, nil, ErrNotFound
	}
	if err != nil {
		return None, nil, err
	}
	role := None
	if p != nil {
		role = userRole(p, b.OwnerID)
		if role != Owner {
			m, err := rs.memberRole(ctx, p.UserID, b)
			if err != nil {
				return None, nil, err
			}
			role = role.Max(m)
		}
	}
	if v != nil && role == None {
		exp, ok, err := rs.linkRole(ctx, v, b)
		if err != nil {
			return None, nil, err
		}
		if ok {
			role, b.LinkID, b.LinkExpires = Viewer, v.LinkID, exp
		}
	}
	return role, b, nil
}

// UserRole is a user's role on boardID by id, as Resolve would give their
// session: None for a disabled or unknown user. The share service uses it
// to decide what to tell the sidecar after a change.
func (rs *Resolver) UserRole(ctx context.Context, userID, boardID string) (Role, error) {
	p, err := rs.principal(ctx, userID)
	if err != nil || p == nil {
		return None, err
	}
	role, err := rs.Resolve(ctx, p, nil, boardID)
	if errors.Is(err, ErrNotFound) {
		return None, nil
	}
	return role, err
}

func (rs *Resolver) principal(ctx context.Context, userID string) (*auth.Principal, error) {
	var username, role, status string
	err := rs.db.R.QueryRowContext(ctx, `SELECT username, role, status FROM users WHERE id = ?`, userID).Scan(&username, &role, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil || status != "active" {
		return nil, err
	}
	return &auth.Principal{UserID: userID, Username: username, Role: auth.Role(role)}, nil
}

// ProjectRole is the caller's role on a project as a whole: owner for a
// site admin or the project's owner, else their project_members role.
// Renaming, archiving and managing members need Owner; adding boards needs
// Editor. ErrNotFound for an unknown or archived project.
func (rs *Resolver) ProjectRole(ctx context.Context, p *auth.Principal, projectID string) (Role, error) {
	var owner string
	err := rs.db.R.QueryRowContext(ctx, `SELECT owner_id FROM projects WHERE id = ? AND archived_at IS NULL`, projectID).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return None, ErrNotFound
	}
	if err != nil {
		return None, err
	}
	if p == nil {
		return None, nil
	}
	role := userRole(p, owner)
	if role == Owner {
		return role, nil
	}
	var m string
	err = rs.db.R.QueryRowContext(ctx, `SELECT role FROM project_members WHERE project_id = ? AND user_id = ?`, projectID, p.UserID).Scan(&m)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return None, err
	}
	return role.Max(ParseRole(m)), nil
}

// userRole: admins and the project owner own every board.
func userRole(p *auth.Principal, projectOwner string) Role {
	if p.IsAdmin() || p.UserID == projectOwner {
		return Owner
	}
	return None
}

// BoardMemberRoleSQL is the role a board_members row (aliased bm, with
// LEFT JOIN share_links l ON l.id = bm.via_link_id) grants now, its one
// argument the current unix ms: the row's role, or once the edit link that
// made it has expired or been revoked, its prior_role (or none). A revoke
// rewrites the rows it finds, but one written by a redemption that raced it
// must not count either. Access resolution and the
// home page's board list both use it, so neither waits for the share
// sweeper to rewrite the row.
const BoardMemberRoleSQL = `CASE WHEN l.revoked_at IS NOT NULL OR (l.expires_at IS NOT NULL AND l.expires_at <= ?) THEN coalesce(bm.prior_role, '') ELSE bm.role END`

// memberRole is the higher of the user's board_members and project_members
// roles. A board row an edit link made stops counting once that link has
// expired, even before the share sweeper rewrites it (docs/contracts.md,
// "Share links", Expiry): it counts as its prior_role, or nothing. When the
// role rests only on a live edit link that expires, b.RoleExpires is set to
// that expiry, so tickets end there.
func (rs *Resolver) memberRole(ctx context.Context, userID string, b *Board) (Role, error) {
	now := db.Millis(rs.now())
	rows, err := rs.db.R.QueryContext(ctx, `SELECT `+BoardMemberRoleSQL+`,
			CASE WHEN l.expires_at IS NOT NULL AND l.expires_at > ? THEN l.expires_at ELSE 0 END, coalesce(bm.prior_role, '')
		FROM board_members bm LEFT JOIN share_links l ON l.id = bm.via_link_id WHERE bm.board_id = ? AND bm.user_id = ?
		UNION ALL SELECT role, 0, '' FROM project_members WHERE project_id = ? AND user_id = ?`, now, now, b.ID, userID, b.ProjectID, userID)
	if err != nil {
		return None, err
	}
	defer func() { _ = rows.Close() }()
	role, floor := None, None // floor: the role without the expiring link
	var exp int64
	for rows.Next() {
		var (
			r, prior string
			e        int64
		)
		if err := rows.Scan(&r, &e, &prior); err != nil {
			return None, err
		}
		role = role.Max(ParseRole(r))
		if e > 0 {
			exp = e
			floor = floor.Max(ParseRole(prior))
		} else {
			floor = floor.Max(ParseRole(r))
		}
	}
	if exp > 0 && floor.rank() < role.rank() {
		b.RoleExpires = db.Time(exp)
	}
	return role, rows.Err()
}

// linkRole checks the share_links row behind a view-link grant. The cookie
// is sealed, but the row decides: same board, a view link, not revoked,
// not expired. It returns the row's expiry.
func (rs *Resolver) linkRole(ctx context.Context, v *ViewLink, b *Board) (time.Time, bool, error) {
	if v.BoardID != b.ID || v.LinkID == "" {
		return time.Time{}, false, nil
	}
	var exp sql.NullInt64
	err := rs.db.R.QueryRowContext(ctx, `SELECT expires_at FROM share_links
		WHERE id = ? AND board_id = ? AND kind = 'view' AND revoked_at IS NULL`, v.LinkID, b.ID).Scan(&exp)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	if exp.Valid {
		t := db.Time(exp.Int64)
		if !rs.now().Before(t) {
			return time.Time{}, false, nil
		}
		return t, true, nil
	}
	return time.Time{}, true, nil
}
