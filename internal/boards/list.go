package boards

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/Battleroid/loom/internal/access"
	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/db"
)

// Project is a project with the live boards the user can see.
type Project struct {
	ID        string
	Slug      string
	Name      string
	OwnerID   string
	OwnerName string
	CreatedAt time.Time
	Role      access.Role // the user's project role (None: they see only boards shared with them)
	Boards    []Board
}

// Owned reports whether the user may rename, archive and share the project.
func (p Project) Owned() bool { return p.Role.AtLeast(access.Owner) }

// CanAddBoards reports whether the user may add boards (project editor).
func (p Project) CanAddBoards() bool { return p.Role.AtLeast(access.Editor) }

// Board is one board row.
type Board struct {
	ID        string      `json:"id"`
	ProjectID string      `json:"projectId"`
	Name      string      `json:"name"`
	Slug      string      `json:"slug"`
	CreatedAt time.Time   `json:"-"`
	UpdatedAt time.Time   `json:"-"`
	Role      access.Role `json:"-"` // the user's effective role (home page)
	// Home page cards: the preview's hash ("" for none), the node count (of
	// the preview when it is newer than the stored projection, else of the
	// projection), and the last change to the board or its doc.
	PreviewHash string    `json:"-"`
	Items       int       `json:"-"`
	EditedAt    time.Time `json:"-"`
}

// PreviewURL is the board's preview image, or "" when it has none.
func (b Board) PreviewURL() string {
	if b.PreviewHash == "" {
		return ""
	}
	return PreviewPath(b.ID, b.PreviewHash)
}

// Owned reports whether the user may rename, delete and share the board.
func (b Board) Owned() bool { return b.Role.AtLeast(access.Owner) }

// Store reads and writes projects and boards.
type Store struct {
	db  *db.DB
	now func() time.Time
}

// NewStore returns a store on d.
func NewStore(d *db.DB) *Store { return &Store{db: d, now: time.Now} }

// Projects lists the live projects p can see, oldest first, with their
// live boards (most recently changed first): projects they own or are a
// member of (every board), and projects where only some boards are shared
// with them (those boards). Site admins see their own and shared projects
// here like anyone else, as owners. A board role an edit link gave counts
// only until that link expires, as in access resolution
// (access.BoardMemberRoleSQL), not until the share sweeper catches up.
func (s *Store) Projects(ctx context.Context, p *auth.Principal) ([]Project, error) {
	uid := p.UserID
	now := db.Millis(s.now())
	rows, err := s.db.R.QueryContext(ctx, `SELECT p.id, p.slug, p.name, p.owner_id, coalesce(nullif(u.display_name, ''), u.username), p.created_at, coalesce(pm.role, '')
		FROM projects p JOIN users u ON u.id = p.owner_id
		LEFT JOIN project_members pm ON pm.project_id = p.id AND pm.user_id = ?
		WHERE p.archived_at IS NULL AND (p.owner_id = ? OR pm.user_id IS NOT NULL OR EXISTS (
			SELECT 1 FROM board_members bm JOIN boards b ON b.id = bm.board_id LEFT JOIN share_links l ON l.id = bm.via_link_id
			WHERE b.project_id = p.id AND b.deleted_at IS NULL AND bm.user_id = ? AND `+access.BoardMemberRoleSQL+` != ''))
		ORDER BY p.created_at, p.id`, uid, uid, uid, now)
	if err != nil {
		return nil, err
	}
	var out []Project
	index := map[string]int{}
	for rows.Next() {
		var (
			pr      Project
			created int64
			role    string
		)
		if err := rows.Scan(&pr.ID, &pr.Slug, &pr.Name, &pr.OwnerID, &pr.OwnerName, &created, &role); err != nil {
			_ = rows.Close()
			return nil, err
		}
		pr.CreatedAt, pr.Role = db.Time(created), access.ParseRole(role)
		if pr.OwnerID == uid || p.IsAdmin() {
			pr.Role = access.Owner
		}
		index[pr.ID] = len(out)
		out = append(out, pr)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil || len(out) == 0 {
		return out, err
	}
	// Edited is the later of the board row (renames) and its doc (every
	// stored update); the list is ordered by it, newest first.
	brows, err := s.db.R.QueryContext(ctx, `SELECT b.id, b.project_id, b.name, b.slug, b.created_at, b.updated_at, coalesce(`+access.BoardMemberRoleSQL+`, ''),
			coalesce(bp.hash, ''),
			CASE WHEN bp.board_id IS NOT NULL AND bp.updated_at >= coalesce(d.snapshot_at, 0) THEN bp.items
				WHEN json_valid(d.projection_json) THEN (SELECT count(*) FROM json_each(d.projection_json, '$.nodes')) ELSE 0 END,
			max(b.updated_at, coalesce(d.updated_at, 0)) AS edited
		FROM boards b LEFT JOIN board_members bm ON bm.board_id = b.id AND bm.user_id = ?
		LEFT JOIN share_links l ON l.id = bm.via_link_id
		LEFT JOIN board_previews bp ON bp.board_id = b.id
		LEFT JOIN board_docs d ON d.board_id = b.id
		JOIN projects p ON p.id = b.project_id
		WHERE b.deleted_at IS NULL AND p.archived_at IS NULL ORDER BY edited DESC, b.id`, now, uid)
	if err != nil {
		return nil, err
	}
	defer func() { _ = brows.Close() }()
	for brows.Next() {
		var (
			b                        Board
			created, updated, edited int64
			role                     string
		)
		if err := brows.Scan(&b.ID, &b.ProjectID, &b.Name, &b.Slug, &created, &updated, &role, &b.PreviewHash, &b.Items, &edited); err != nil {
			return nil, err
		}
		i, ok := index[b.ProjectID]
		if !ok {
			continue
		}
		pr := &out[i]
		b.Role = pr.Role.Max(access.ParseRole(role))
		if b.Role == access.None {
			continue
		}
		b.CreatedAt, b.UpdatedAt, b.EditedAt = db.Time(created), db.Time(updated), db.Time(edited)
		pr.Boards = append(pr.Boards, b)
	}
	return out, brows.Err()
}

// ErrGone means the board or project is deleted, archived or unknown.
var ErrGone = errors.New("boards: not found")

func one(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrGone
	}
	return nil
}

// RenameBoard renames a live board. Its slug stays (links use the id).
func (s *Store) RenameBoard(ctx context.Context, id, name string, actor accounts.AuditEntry) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		if err := one(tx.ExecContext(ctx, `UPDATE boards SET name = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL`, name, db.Millis(s.now()), id)); err != nil {
			return err
		}
		actor.Action, actor.Target, actor.Details = "board.rename", "board:"+id, map[string]any{"name": name}
		return accounts.AuditTx(ctx, tx, actor)
	})
}

// DeleteBoard soft-deletes a board (deleted_at); the internal API then
// answers 404 for it.
func (s *Store) DeleteBoard(ctx context.Context, id string, actor accounts.AuditEntry) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		now := db.Millis(s.now())
		if err := one(tx.ExecContext(ctx, `UPDATE boards SET deleted_at = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL`, now, now, id)); err != nil {
			return err
		}
		actor.Action, actor.Target = "board.delete", "board:"+id
		return accounts.AuditTx(ctx, tx, actor)
	})
}

// RenameProject renames a live project.
func (s *Store) RenameProject(ctx context.Context, id, name string, actor accounts.AuditEntry) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		if err := one(tx.ExecContext(ctx, `UPDATE projects SET name = ? WHERE id = ? AND archived_at IS NULL`, name, id)); err != nil {
			return err
		}
		actor.Action, actor.Target, actor.Details = "project.rename", "project:"+id, map[string]any{"name": name}
		return accounts.AuditTx(ctx, tx, actor)
	})
}

// ArchiveProject archives a project: it and its boards resolve to no
// access, and it leaves every home page. It returns its live boards.
func (s *Store) ArchiveProject(ctx context.Context, id string, actor accounts.AuditEntry) ([]string, error) {
	var boards []string
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		if err := one(tx.ExecContext(ctx, `UPDATE projects SET archived_at = ? WHERE id = ? AND archived_at IS NULL`, db.Millis(s.now()), id)); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT id FROM boards WHERE project_id = ? AND deleted_at IS NULL`, id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var b string
			if err := rows.Scan(&b); err != nil {
				_ = rows.Close()
				return err
			}
			boards = append(boards, b)
		}
		_ = rows.Close()
		actor.Action, actor.Target = "project.archive", "project:"+id
		return accounts.AuditTx(ctx, tx, actor)
	})
	return boards, err
}

// DisplayName is the user's display name, or fallback (their username).
func (s *Store) DisplayName(ctx context.Context, uid, fallback string) string {
	var n sql.NullString
	if err := s.db.R.QueryRowContext(ctx, `SELECT display_name FROM users WHERE id = ?`, uid).Scan(&n); err != nil || n.String == "" {
		return fallback
	}
	return n.String
}

// Listing is a project as the "All projects" (site admins) and "Archived"
// sections of the home page show it.
type Listing struct {
	ID, Name, OwnerID, OwnerName string
	CreatedAt                    time.Time
	ArchivedAt                   time.Time // zero: live
	Boards                       []Board   // live boards (All projects only)
	BoardCount                   int
}

// AllProjects lists every live project with its owner and live boards, for
// site admins, leaving out those in skip (already on their own list).
func (s *Store) AllProjects(ctx context.Context, skip map[string]bool) ([]Listing, error) {
	out, err := s.listings(ctx, `p.archived_at IS NULL`)
	if err != nil {
		return nil, err
	}
	kept := out[:0]
	index := map[string]int{}
	for _, l := range out {
		if !skip[l.ID] {
			index[l.ID] = len(kept)
			kept = append(kept, l)
		}
	}
	if len(kept) == 0 {
		return kept, nil
	}
	rows, err := s.db.R.QueryContext(ctx, `SELECT b.id, b.project_id, b.name, b.slug, b.created_at, b.updated_at FROM boards b
		JOIN projects p ON p.id = b.project_id WHERE b.deleted_at IS NULL AND p.archived_at IS NULL ORDER BY b.updated_at DESC, b.id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			b                Board
			created, updated int64
		)
		if err := rows.Scan(&b.ID, &b.ProjectID, &b.Name, &b.Slug, &created, &updated); err != nil {
			return nil, err
		}
		if i, ok := index[b.ProjectID]; ok {
			b.CreatedAt, b.UpdatedAt, b.Role = db.Time(created), db.Time(updated), access.Owner
			kept[i].Boards = append(kept[i].Boards, b)
		}
	}
	return kept, rows.Err()
}

// ArchivedProjects lists the archived projects p may restore: their own,
// or every one for a site admin. Newest archive first.
func (s *Store) ArchivedProjects(ctx context.Context, p *auth.Principal) ([]Listing, error) {
	if p.IsAdmin() {
		return s.listings(ctx, `p.archived_at IS NOT NULL AND p.deleted_at IS NULL ORDER BY p.archived_at DESC, p.id`)
	}
	return s.listings(ctx, `p.archived_at IS NOT NULL AND p.deleted_at IS NULL AND p.owner_id = ? ORDER BY p.archived_at DESC, p.id`, p.UserID)
}

func (s *Store) listings(ctx context.Context, where string, args ...any) ([]Listing, error) {
	if !strings.Contains(where, "ORDER BY") {
		where += ` ORDER BY lower(p.name), p.id`
	}
	rows, err := s.db.R.QueryContext(ctx, `SELECT p.id, p.name, p.owner_id, coalesce(nullif(u.display_name, ''), u.username), p.created_at, p.archived_at,
		(SELECT count(*) FROM boards b WHERE b.project_id = p.id AND b.deleted_at IS NULL)
		FROM projects p JOIN users u ON u.id = p.owner_id WHERE `+where, args...) // #nosec G202 -- where is a constant from this file
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Listing{}
	for rows.Next() {
		var (
			l        Listing
			created  int64
			archived sql.NullInt64
		)
		if err := rows.Scan(&l.ID, &l.Name, &l.OwnerID, &l.OwnerName, &created, &archived, &l.BoardCount); err != nil {
			return nil, err
		}
		l.CreatedAt = db.Time(created)
		if archived.Valid {
			l.ArchivedAt = db.Time(archived.Int64)
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// RestoreProject brings an archived project back, with the boards it had
// (deleted boards stay deleted). Only its owner or a site admin may.
// ErrGone when it is unknown, not archived, or not theirs.
func (s *Store) RestoreProject(ctx context.Context, p *auth.Principal, id string, actor accounts.AuditEntry) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		q := `UPDATE projects SET archived_at = NULL WHERE id = ? AND archived_at IS NOT NULL AND deleted_at IS NULL`
		args := []any{id}
		if !p.IsAdmin() {
			q += ` AND owner_id = ?`
			args = append(args, p.UserID)
		}
		if err := one(tx.ExecContext(ctx, q, args...)); err != nil {
			return err
		}
		actor.Action, actor.Target = "project.restore", "project:"+id
		return accounts.AuditTx(ctx, tx, actor)
	})
}

// ProjectState is a project as delete sees it: its owner and whether it is
// archived. ErrGone for an unknown or deleted project.
func (s *Store) ProjectState(ctx context.Context, id string) (owner string, archived bool, err error) {
	var at sql.NullInt64
	err = s.db.R.QueryRowContext(ctx, `SELECT owner_id, archived_at FROM projects WHERE id = ? AND deleted_at IS NULL`, id).Scan(&owner, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, ErrGone
	}
	return owner, at.Valid, err
}

// DeleteProject soft-deletes a project, archived or not: deleted_at on it
// and on every live board in it (so /b/, the APIs and share links answer
// 404, and the sidecar's next post or snapshot finds the board gone). It
// also sets archived_at when unset, so every live-project check leaves it
// out. It returns the boards it deleted, for the kick. internal/purge
// removes it all for good after LOOM_DELETED_BOARD_RETENTION.
func (s *Store) DeleteProject(ctx context.Context, id string, actor accounts.AuditEntry) ([]string, error) {
	var boards []string
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		now := db.Millis(s.now())
		if err := one(tx.ExecContext(ctx, `UPDATE projects SET deleted_at = ?, archived_at = coalesce(archived_at, ?) WHERE id = ? AND deleted_at IS NULL`, now, now, id)); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT id FROM boards WHERE project_id = ? AND deleted_at IS NULL ORDER BY id`, id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var b string
			if err := rows.Scan(&b); err != nil {
				_ = rows.Close()
				return err
			}
			boards = append(boards, b)
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE boards SET deleted_at = ?, updated_at = ? WHERE project_id = ? AND deleted_at IS NULL`, now, now, id); err != nil {
			return err
		}
		actor.Action, actor.Target, actor.Details = "project.delete", "project:"+id, map[string]any{"boards": len(boards)}
		return accounts.AuditTx(ctx, tx, actor)
	})
	return boards, err
}
