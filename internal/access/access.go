// Package access decides what a caller may do on a board.
//
// Resolve takes both kinds of caller loom has: a signed-in Principal and an
// anonymous ViewLink (the loom_view cookie from a share link, M1). Exactly
// one, or neither, is set; neither resolves to no role.
//
// M0 rules: a site admin is owner of every board, and the project owner is
// owner of every board in the project. Everyone else has no role.
//
// Extension point for M1 (migrations 0200-0299). Resolve walks the rules
// below in order and keeps the highest role any of them grants:
//
//  1. the board exists and is not deleted (else ErrNotFound);
//  2. site admin, project owner: owner (M0);
//  3. board_members(board_id, user_id, role), then
//     project_members(project_id, user_id, role): add a lookup in
//     memberRole and take max with what is there;
//  4. a ViewLink: the share_links row must exist, belong to this board,
//     not be revoked and not be expired; it grants viewer, never more.
//
// Callers never compare role strings themselves: they use Role.AtLeast, so
// a new rule changes nothing at the call sites.
package access

import (
	"context"
	"database/sql"
	"errors"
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

// ViewLink is an anonymous viewer's share link, as read from the loom_view
// cookie (M1). M0 never makes one; Resolve already takes it so the
// signature does not change when share links arrive.
type ViewLink struct {
	LinkID  string
	BoardID string    // the board the cookie was issued for
	Expires time.Time // zero: no expiry
}

// ErrNotFound means the board does not exist or is deleted.
var ErrNotFound = errors.New("access: board not found")

// Board is what Resolve read about the board, for callers that render it.
type Board struct {
	ID          string
	Name        string
	ProjectID   string
	ProjectName string
	OwnerID     string // the project owner
}

// Resolver answers board-role questions from the database.
type Resolver struct {
	db  *db.DB
	now func() time.Time
}

// New returns a resolver on d.
func New(d *db.DB) *Resolver { return &Resolver{db: d, now: time.Now} }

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
		WHERE b.id = ? AND b.deleted_at IS NULL`, boardID).Scan(&b.Name, &b.ProjectID, &b.ProjectName, &b.OwnerID)
	if errors.Is(err, sql.ErrNoRows) {
		return None, nil, ErrNotFound
	}
	if err != nil {
		return None, nil, err
	}
	role := None
	if p != nil {
		role = role.Max(userRole(p, b.OwnerID))
		m, err := rs.memberRole(ctx, p.UserID, b)
		if err != nil {
			return None, nil, err
		}
		role = role.Max(m)
	}
	if v != nil && p == nil {
		l, err := rs.linkRole(ctx, v, b)
		if err != nil {
			return None, nil, err
		}
		role = role.Max(l)
	}
	return role, b, nil
}

// ProjectRole is the caller's role on a project as a whole (creating boards
// in it needs Owner in M0). ErrNotFound for an unknown or archived project.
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
	// M1: take max with project_members here.
	return userRole(p, owner), nil
}

// userRole is the M0 rule: admins and the project owner own every board.
func userRole(p *auth.Principal, projectOwner string) Role {
	if p.IsAdmin() || p.UserID == projectOwner {
		return Owner
	}
	return None
}

// memberRole is where M1's board_members and project_members lookups go.
func (rs *Resolver) memberRole(ctx context.Context, userID string, b *Board) (Role, error) {
	_, _, _ = ctx, userID, b
	return None, nil
}

// linkRole is where M1 checks the share_links row behind a ViewLink. Until
// then no link is valid.
func (rs *Resolver) linkRole(ctx context.Context, v *ViewLink, b *Board) (Role, error) {
	_ = ctx
	if v.BoardID != b.ID || (!v.Expires.IsZero() && !rs.now().Before(v.Expires)) {
		return None, nil
	}
	return None, nil // M1: Viewer when the link row is live
}
