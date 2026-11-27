package boards

import (
	"context"
	"database/sql"
	"errors"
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
// here like anyone else, as owners.
func (s *Store) Projects(ctx context.Context, p *auth.Principal) ([]Project, error) {
	uid := p.UserID
	rows, err := s.db.R.QueryContext(ctx, `SELECT p.id, p.slug, p.name, p.owner_id, coalesce(nullif(u.display_name, ''), u.username), p.created_at, coalesce(pm.role, '')
		FROM projects p JOIN users u ON u.id = p.owner_id
		LEFT JOIN project_members pm ON pm.project_id = p.id AND pm.user_id = ?
		WHERE p.archived_at IS NULL AND (p.owner_id = ? OR pm.user_id IS NOT NULL OR EXISTS (
			SELECT 1 FROM board_members bm JOIN boards b ON b.id = bm.board_id WHERE b.project_id = p.id AND b.deleted_at IS NULL AND bm.user_id = ?))
		ORDER BY p.created_at, p.id`, uid, uid, uid)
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
	brows, err := s.db.R.QueryContext(ctx, `SELECT b.id, b.project_id, b.name, b.slug, b.created_at, b.updated_at, coalesce(bm.role, '')
		FROM boards b LEFT JOIN board_members bm ON bm.board_id = b.id AND bm.user_id = ?
		JOIN projects p ON p.id = b.project_id
		WHERE b.deleted_at IS NULL AND p.archived_at IS NULL ORDER BY b.updated_at DESC, b.id`, uid)
	if err != nil {
		return nil, err
	}
	defer func() { _ = brows.Close() }()
	for brows.Next() {
		var (
			b                Board
			created, updated int64
			role             string
		)
		if err := brows.Scan(&b.ID, &b.ProjectID, &b.Name, &b.Slug, &created, &updated, &role); err != nil {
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
		b.CreatedAt, b.UpdatedAt = db.Time(created), db.Time(updated)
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
