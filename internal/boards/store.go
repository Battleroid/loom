package boards

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/db"
	"github.com/Battleroid/loom/internal/ids"
)

// Project is a project with its live boards.
type Project struct {
	ID        string
	Slug      string
	Name      string
	OwnerID   string
	CreatedAt time.Time
	Boards    []Board
}

// Board is one board row.
type Board struct {
	ID        string    `json:"id"`
	ProjectID string    `json:"projectId"`
	Name      string    `json:"name"`
	Slug      string    `json:"slug"`
	CreatedAt time.Time `json:"-"`
	UpdatedAt time.Time `json:"-"`
}

// Store reads and writes projects and boards.
type Store struct {
	db  *db.DB
	now func() time.Time
}

// NewStore returns a store on d.
func NewStore(d *db.DB) *Store { return &Store{db: d, now: time.Now} }

// Projects lists the live projects ownerID owns, oldest first, with their
// live boards (newest first). M1 adds projects shared with the user.
func (s *Store) Projects(ctx context.Context, ownerID string) ([]Project, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT p.id, p.slug, p.name, p.owner_id, p.created_at,
		b.id, b.name, b.slug, b.created_at, b.updated_at
		FROM projects p LEFT JOIN boards b ON b.project_id = p.id AND b.deleted_at IS NULL
		WHERE p.owner_id = ? AND p.archived_at IS NULL
		ORDER BY p.created_at, p.id, b.updated_at DESC, b.id`, ownerID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Project
	for rows.Next() {
		var (
			p                  Project
			pCreated           int64
			bID, bName, bSlug  sql.NullString
			bCreated, bUpdated sql.NullInt64
		)
		if err := rows.Scan(&p.ID, &p.Slug, &p.Name, &p.OwnerID, &pCreated, &bID, &bName, &bSlug, &bCreated, &bUpdated); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].ID != p.ID {
			p.CreatedAt = db.Time(pCreated)
			out = append(out, p)
		}
		if bID.Valid {
			last := &out[len(out)-1]
			last.Boards = append(last.Boards, Board{ID: bID.String, ProjectID: p.ID, Name: bName.String, Slug: bSlug.String,
				CreatedAt: db.Time(bCreated.Int64), UpdatedAt: db.Time(bUpdated.Int64)})
		}
	}
	return out, rows.Err()
}

// CleanName trims a project or board name and checks its length.
func CleanName(name string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		return "", fmt.Errorf("Give it a name.")
	}
	if len([]rune(name)) > 80 {
		return "", fmt.Errorf("Names are at most 80 characters.")
	}
	return name, nil
}

// Slugify makes a lowercase, dash-separated slug from a name.
func Slugify(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		switch {
		case r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)):
			b.WriteRune(r)
			dash = false
		case b.Len() > 0 && !dash:
			b.WriteByte('-')
			dash = true
		}
	}
	s := strings.Trim(b.String(), "-")
	if len(s) > 48 {
		s = strings.Trim(s[:48], "-")
	}
	if s == "" {
		return "untitled"
	}
	return s
}

// freeSlug returns base, or base-2, base-3, … whichever is unused by exists.
func freeSlug(base string, exists func(string) (bool, error)) (string, error) {
	for i := 1; i <= 1000; i++ {
		cand := base
		if i > 1 {
			cand = fmt.Sprintf("%s-%d", base, i)
		}
		taken, err := exists(cand)
		if err != nil {
			return "", err
		}
		if !taken {
			return cand, nil
		}
	}
	return base + "-" + ids.New()[:6], nil
}

// CreateProject creates a project owned by ownerID.
func (s *Store) CreateProject(ctx context.Context, ownerID, name string, actor accounts.AuditEntry) (*Project, error) {
	p := &Project{ID: ids.New(), Name: name, OwnerID: ownerID, CreatedAt: s.now()}
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		var err error
		p.Slug, err = freeSlug(Slugify(name), func(c string) (bool, error) {
			var t bool
			err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM projects WHERE slug = ?)`, c).Scan(&t)
			return t, err
		})
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO projects (id, slug, name, owner_id, created_at) VALUES (?, ?, ?, ?, ?)`,
			p.ID, p.Slug, p.Name, ownerID, db.Millis(p.CreatedAt)); err != nil {
			return err
		}
		actor.Action, actor.Target = "project.create", "project:"+p.ID
		actor.Details = map[string]any{"name": name}
		return accounts.AuditTx(ctx, tx, actor)
	})
	if err != nil {
		return nil, err
	}
	return p, nil
}

// CreateBoard creates a board in projectID, with its (empty) board_docs row.
func (s *Store) CreateBoard(ctx context.Context, projectID, createdBy, name string, actor accounts.AuditEntry) (*Board, error) {
	now := s.now()
	b := &Board{ID: ids.New(), ProjectID: projectID, Name: name, CreatedAt: now, UpdatedAt: now}
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		var err error
		b.Slug, err = freeSlug(Slugify(name), func(c string) (bool, error) {
			var t bool
			err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM boards WHERE project_id = ? AND slug = ? AND deleted_at IS NULL)`, projectID, c).Scan(&t)
			return t, err
		})
		if err != nil {
			return err
		}
		ms := db.Millis(now)
		if _, err := tx.ExecContext(ctx, `INSERT INTO boards (id, project_id, name, slug, created_by, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			b.ID, projectID, name, b.Slug, createdBy, ms, ms); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO board_docs (board_id, updated_at) VALUES (?, ?)`, b.ID, ms); err != nil {
			return err
		}
		actor.Action, actor.Target = "board.create", "board:"+b.ID
		actor.Details = map[string]any{"name": name, "project": projectID}
		return accounts.AuditTx(ctx, tx, actor)
	})
	if err != nil {
		return nil, err
	}
	return b, nil
}
