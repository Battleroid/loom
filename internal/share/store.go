package share

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/Battleroid/loom/internal/access"
	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/db"
	"github.com/Battleroid/loom/internal/ids"
)

// Link kinds.
const (
	KindView = "view"
	KindEdit = "edit"
)

// Errors the handlers map to statuses.
var (
	ErrNoUser     = errors.New("share: no such user")
	ErrNoLink     = errors.New("share: no such link")
	ErrIsOwner    = errors.New("share: user owns the project")
	ErrNotAMember = errors.New("share: not a member")
)

// Link is one share_links row.
type Link struct {
	ID         string     `json:"id"`
	BoardID    string     `json:"boardId"`
	Kind       string     `json:"kind"`
	Label      string     `json:"label"`
	CreatedBy  string     `json:"createdBy"`
	CreatedAt  time.Time  `json:"createdAt"`
	ExpiresAt  *time.Time `json:"expiresAt"`
	RevokedAt  *time.Time `json:"-"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
	Uses       int        `json:"uses"`
	Expired    bool       `json:"expired"`
	Members    int        `json:"members"` // edit links: users who joined through it
}

// UserRef is a user as member lists and the picker show them. Emails are
// never included.
type UserRef struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Name     string `json:"name"`
	Avatar   string `json:"avatar,omitempty"` // /avatars/{id}/64?v=…, when they have one
}

// Member is one person with access to a board or a project.
type Member struct {
	UserRef
	Role        access.Role `json:"role"`        // effective on this board (or project)
	BoardRole   access.Role `json:"boardRole"`   // their board_members row, if any
	ViaLink     bool        `json:"viaLink"`     // that row came from an edit link
	ProjectRole access.Role `json:"projectRole"` // inherited from the project
	Owner       bool        `json:"owner"`       // the project's owner (not editable)
}

// Store reads and writes members and links.
type Store struct {
	db  *db.DB
	now func() time.Time
}

// NewStore returns a store on d.
func NewStore(d *db.DB) *Store { return &Store{db: d, now: time.Now} }

func newToken() (raw string, hash []byte) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand never fails on supported platforms
	}
	raw = base64.RawURLEncoding.EncodeToString(b)
	return raw, hashToken(raw)
}

func hashToken(raw string) []byte {
	h := sha256.Sum256([]byte(raw))
	return h[:]
}

// validToken rejects malformed tokens before any lookup.
func validToken(raw string) bool {
	if len(raw) != 43 {
		return false
	}
	_, err := base64.RawURLEncoding.DecodeString(raw)
	return err == nil
}

func nullMillis(t *time.Time) any {
	if t == nil {
		return nil
	}
	return db.Millis(*t)
}

// CreateLink makes a link and returns it with its token (shown once).
func (s *Store) CreateLink(ctx context.Context, boardID, kind, label string, expires *time.Time, actor accounts.AuditEntry) (*Link, string, error) {
	raw, hash := newToken()
	l := &Link{ID: ids.New(), BoardID: boardID, Kind: kind, Label: label, CreatedBy: actor.ActorUserID, CreatedAt: s.now(), ExpiresAt: expires}
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		var by any
		if actor.ActorUserID != "" {
			by = actor.ActorUserID
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO share_links (id, board_id, kind, token_hash, label, created_by, created_at, expires_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, l.ID, boardID, kind, hash, label, by, db.Millis(l.CreatedAt), nullMillis(expires)); err != nil {
			return err
		}
		actor.Action, actor.Target = "link.create", "board:"+boardID
		actor.Details = map[string]any{"link": l.ID, "kind": kind, "expires": nullMillis(expires)}
		return accounts.AuditTx(ctx, tx, actor)
	})
	if err != nil {
		return nil, "", err
	}
	return l, raw, nil
}

const linkCols = `l.id, l.board_id, l.kind, l.label, coalesce(l.created_by, ''), l.created_at, l.expires_at, l.revoked_at, l.last_used_at, l.uses`

type scanner interface{ Scan(dest ...any) error }

func (s *Store) scanLink(row scanner, extra ...any) (*Link, error) {
	var (
		l                  Link
		created            int64
		exp, rev, lastUsed sql.NullInt64
	)
	dest := append([]any{&l.ID, &l.BoardID, &l.Kind, &l.Label, &l.CreatedBy, &created, &exp, &rev, &lastUsed, &l.Uses}, extra...)
	if err := row.Scan(dest...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNoLink
		}
		return nil, err
	}
	l.CreatedAt, l.ExpiresAt, l.RevokedAt, l.LastUsedAt = db.Time(created), db.NullTime(exp), db.NullTime(rev), db.NullTime(lastUsed)
	l.Expired = l.ExpiresAt != nil && !s.now().Before(*l.ExpiresAt)
	return &l, nil
}

// Links lists a board's links that are not revoked, newest first.
func (s *Store) Links(ctx context.Context, boardID string) ([]Link, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT `+linkCols+`, (SELECT count(*) FROM board_members m WHERE m.via_link_id = l.id)
		FROM share_links l WHERE l.board_id = ? AND l.revoked_at IS NULL ORDER BY l.created_at DESC, l.id`, boardID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Link{}
	for rows.Next() {
		var n int
		l, err := s.scanLink(rows, &n)
		if err != nil {
			return nil, err
		}
		l.Members = n
		out = append(out, *l)
	}
	return out, rows.Err()
}

// LinkByToken finds a live link (not revoked, not expired, on a live board
// in a live project) by its raw token. Anything else is ErrNoLink.
func (s *Store) LinkByToken(ctx context.Context, raw string) (*Link, error) {
	if !validToken(raw) {
		return nil, ErrNoLink
	}
	l, err := s.scanLink(s.db.R.QueryRowContext(ctx, `SELECT `+linkCols+` FROM share_links l
		JOIN boards b ON b.id = l.board_id JOIN projects p ON p.id = b.project_id
		WHERE l.token_hash = ? AND l.revoked_at IS NULL AND b.deleted_at IS NULL AND p.archived_at IS NULL`, hashToken(raw)))
	if err != nil {
		return nil, err
	}
	if l.Expired {
		return nil, ErrNoLink
	}
	return l, nil
}

// TouchLink counts one use.
func (s *Store) TouchLink(ctx context.Context, id string) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE share_links SET uses = uses + 1, last_used_at = ? WHERE id = ?`, db.Millis(s.now()), id)
		return err
	})
}

// RevokeLink revokes a link on boardID. Members who joined through it lose
// that access: their row is deleted, or set back to the explicit role they
// had before. It returns those users.
func (s *Store) RevokeLink(ctx context.Context, boardID, linkID string, actor accounts.AuditEntry) ([]string, error) {
	var users []string
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE share_links SET revoked_at = ? WHERE id = ? AND board_id = ? AND revoked_at IS NULL`,
			db.Millis(s.now()), linkID, boardID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNoLink
		}
		rows, err := tx.QueryContext(ctx, `SELECT user_id FROM board_members WHERE via_link_id = ?`, linkID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var u string
			if err := rows.Scan(&u); err != nil {
				_ = rows.Close()
				return err
			}
			users = append(users, u)
		}
		_ = rows.Close()
		if _, err := tx.ExecContext(ctx, `DELETE FROM board_members WHERE via_link_id = ? AND prior_role IS NULL`, linkID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE board_members SET role = prior_role, prior_role = NULL, via_link_id = NULL, updated_at = ?
			WHERE via_link_id = ?`, db.Millis(s.now()), linkID); err != nil {
			return err
		}
		actor.Action, actor.Target = "link.revoke", "board:"+boardID
		actor.Details = map[string]any{"link": linkID, "members": len(users)}
		return accounts.AuditTx(ctx, tx, actor)
	})
	return users, err
}

// RedeemEdit makes userID an editor of the link's board through the link.
// An explicit viewer is raised to editor and keeps viewer as the role to
// fall back to if the link is revoked. A user who already has editor or
// owner (explicitly or through another link) is left alone.
// The link is read again inside the transaction: one revoked (or expired,
// or whose board went away) since the caller looked it up is ErrNoLink, so
// a redemption racing a revoke can't leave an editor row behind.
func (s *Store) RedeemEdit(ctx context.Context, l *Link, userID string, actor accounts.AuditEntry) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		var live bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM share_links l
			JOIN boards b ON b.id = l.board_id JOIN projects p ON p.id = b.project_id
			WHERE l.id = ? AND l.board_id = ? AND l.kind = 'edit' AND l.revoked_at IS NULL AND (l.expires_at IS NULL OR l.expires_at > ?)
			AND b.deleted_at IS NULL AND p.archived_at IS NULL)`, l.ID, l.BoardID, db.Millis(s.now())).Scan(&live); err != nil {
			return err
		}
		if !live {
			return ErrNoLink
		}
		// A row from an edit link that has expired (and not been swept yet)
		// no longer counts: apply it first, so it is not mistaken for an
		// editor role.
		if _, err := s.expireTx(ctx, tx, l.BoardID, userID); err != nil {
			return err
		}
		var role string
		var via sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT role, via_link_id FROM board_members WHERE board_id = ? AND user_id = ?`, l.BoardID, userID).Scan(&role, &via)
		now := db.Millis(s.now())
		switch {
		case errors.Is(err, sql.ErrNoRows):
			_, err = tx.ExecContext(ctx, `INSERT INTO board_members (board_id, user_id, role, via_link_id, added_by, created_at, updated_at)
				VALUES (?, ?, 'editor', ?, NULL, ?, ?)`, l.BoardID, userID, l.ID, now, now)
		case err != nil:
			return err
		case access.ParseRole(role).AtLeast(access.Editor):
			return nil
		default: // an explicit viewer
			_, err = tx.ExecContext(ctx, `UPDATE board_members SET role = 'editor', via_link_id = ?, prior_role = ?, updated_at = ?
				WHERE board_id = ? AND user_id = ?`, l.ID, role, now, l.BoardID, userID)
		}
		if err != nil {
			return err
		}
		actor.Action, actor.Target = "link.redeem", "board:"+l.BoardID
		actor.Details = map[string]any{"link": l.ID, "user": userID}
		return accounts.AuditTx(ctx, tx, actor)
	})
}

const refCols = `u.id, u.username, coalesce(nullif(u.display_name, ''), u.username)`

// FindUser finds an active user by username or email (case-insensitive).
// An email must be a whole, exact address: nothing else matches it.
func (s *Store) FindUser(ctx context.Context, who string) (*UserRef, error) {
	who = strings.TrimSpace(who)
	col := "username"
	if strings.Contains(who, "@") {
		col = "email"
		var err error
		if who, err = accounts.NormalizeEmail(who); err != nil {
			return nil, ErrNoUser
		}
	}
	var u UserRef
	q := `SELECT ` + refCols + ` FROM users u WHERE u.` + col + ` = ? AND u.status = 'active'` // #nosec G202 -- col is one of two constants
	err := s.db.R.QueryRowContext(ctx, q, who).Scan(&u.ID, &u.Username, &u.Name)
	if errors.Is(err, sql.ErrNoRows) || who == "" {
		return nil, ErrNoUser
	}
	return &u, err
}

// Directory lists active users for the member picker: those whose username
// or display name starts with q (all when q is empty), at most limit.
func (s *Store) Directory(ctx context.Context, q string, limit int) ([]UserRef, error) {
	q = strings.ToLower(strings.TrimSpace(q))
	like := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q) + "%"
	rows, err := s.db.R.QueryContext(ctx, `SELECT `+refCols+` FROM users u WHERE u.status = 'active'
		AND (lower(u.username) LIKE ? ESCAPE '\' OR lower(coalesce(u.display_name, '')) LIKE ? ESCAPE '\')
		ORDER BY lower(u.username) LIMIT ?`, like, like, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []UserRef{}
	for rows.Next() {
		var u UserRef
		if err := rows.Scan(&u.ID, &u.Username, &u.Name); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// BoardMembers lists everyone with a role on the board through a row or
// the project: the project owner, project members and board members.
// Site admins are owners of every board and are listed only when they
// also have a row.
func (s *Store) BoardMembers(ctx context.Context, b *access.Board) ([]Member, error) {
	// A row from an expired or revoked edit link counts as its prior role
	// (or nothing) at once, as in access, before the sweep rewrites it.
	now := db.Millis(s.now())
	rows, err := s.db.R.QueryContext(ctx, `SELECT `+refCols+`, 'p', 'owner', 0 FROM users u WHERE u.id = ?
		UNION ALL SELECT `+refCols+`, 'm', pm.role, 0 FROM project_members pm JOIN users u ON u.id = pm.user_id WHERE pm.project_id = ?
		UNION ALL SELECT `+refCols+`, 'b', `+access.BoardMemberRoleSQL+`,
			bm.via_link_id IS NOT NULL AND l.revoked_at IS NULL AND (l.expires_at IS NULL OR l.expires_at > ?)
		FROM board_members bm JOIN users u ON u.id = bm.user_id LEFT JOIN share_links l ON l.id = bm.via_link_id WHERE bm.board_id = ?`,
		b.OwnerID, b.ProjectID, now, now, b.ID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	by := map[string]*Member{}
	for rows.Next() {
		var (
			u         UserRef
			src, role string
			via       bool
		)
		if err := rows.Scan(&u.ID, &u.Username, &u.Name, &src, &role, &via); err != nil {
			return nil, err
		}
		m := by[u.ID]
		if m == nil {
			m = &Member{UserRef: u}
			by[u.ID] = m
		}
		r := access.ParseRole(role)
		if src == "b" && r == access.None && m.Role == access.None && !m.Owner && m.ProjectRole == access.None {
			delete(by, u.ID) // only an expired link row: not a member
			continue
		}
		switch src {
		case "p":
			m.Owner, m.ProjectRole = true, access.Owner
		case "m":
			m.ProjectRole = m.ProjectRole.Max(r)
		case "b":
			m.BoardRole, m.ViaLink = r, via
		}
		m.Role = m.ProjectRole.Max(m.BoardRole)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return s.withAvatars(ctx, sortMembers(by)), nil
}

func sortMembers(by map[string]*Member) []Member {
	out := make([]Member, 0, len(by))
	for _, m := range by {
		out = append(out, *m)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Owner != out[j].Owner {
			return out[i].Owner
		}
		return strings.ToLower(out[i].Username) < strings.ToLower(out[j].Username)
	})
	return out
}

// SetBoardMember gives userID an explicit role on the board. It replaces
// whatever row they had, including one from an edit link, so the role no
// longer depends on the link.
func (s *Store) SetBoardMember(ctx context.Context, boardID, userID string, role access.Role, actor accounts.AuditEntry) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		now := db.Millis(s.now())
		var by any
		if actor.ActorUserID != "" {
			by = actor.ActorUserID
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO board_members (board_id, user_id, role, added_by, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (board_id, user_id) DO UPDATE SET role = excluded.role, via_link_id = NULL, prior_role = NULL, updated_at = excluded.updated_at`,
			boardID, userID, string(role), by, now, now); err != nil {
			return err
		}
		actor.Action, actor.Target = "member.set", "board:"+boardID
		actor.Details = map[string]any{"user": userID, "role": string(role)}
		return accounts.AuditTx(ctx, tx, actor)
	})
}

// RemoveBoardMember deletes userID's board row. ErrNotAMember when there is
// none.
func (s *Store) RemoveBoardMember(ctx context.Context, boardID, userID string, actor accounts.AuditEntry) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM board_members WHERE board_id = ? AND user_id = ?`, boardID, userID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotAMember
		}
		actor.Action, actor.Target = "member.remove", "board:"+boardID
		actor.Details = map[string]any{"user": userID}
		return accounts.AuditTx(ctx, tx, actor)
	})
}

// Project is what the project member routes need about a project.
type Project struct {
	ID, Name, OwnerID string
}

// ProjectByID reads a live project.
func (s *Store) ProjectByID(ctx context.Context, id string) (*Project, error) {
	p := &Project{ID: id}
	err := s.db.R.QueryRowContext(ctx, `SELECT name, owner_id FROM projects WHERE id = ? AND archived_at IS NULL`, id).Scan(&p.Name, &p.OwnerID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, access.ErrNotFound
	}
	return p, err
}

// ProjectMembers lists the project's owner and members.
func (s *Store) ProjectMembers(ctx context.Context, p *Project) ([]Member, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT `+refCols+`, 'p', 'owner' FROM users u WHERE u.id = ?
		UNION ALL SELECT `+refCols+`, 'm', pm.role FROM project_members pm JOIN users u ON u.id = pm.user_id WHERE pm.project_id = ?`, p.OwnerID, p.ID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	by := map[string]*Member{}
	for rows.Next() {
		var (
			u         UserRef
			src, role string
		)
		if err := rows.Scan(&u.ID, &u.Username, &u.Name, &src, &role); err != nil {
			return nil, err
		}
		m := by[u.ID]
		if m == nil {
			m = &Member{UserRef: u}
			by[u.ID] = m
		}
		if src == "p" {
			m.Owner = true
		}
		m.ProjectRole = m.ProjectRole.Max(access.ParseRole(role))
		m.Role = m.ProjectRole
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return s.withAvatars(ctx, sortMembers(by)), nil
}

// SetProjectMember gives userID a role on the project.
func (s *Store) SetProjectMember(ctx context.Context, projectID, userID string, role access.Role, actor accounts.AuditEntry) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		now := db.Millis(s.now())
		var by any
		if actor.ActorUserID != "" {
			by = actor.ActorUserID
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO project_members (project_id, user_id, role, added_by, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (project_id, user_id) DO UPDATE SET role = excluded.role, updated_at = excluded.updated_at`,
			projectID, userID, string(role), by, now, now); err != nil {
			return err
		}
		actor.Action, actor.Target = "member.set", "project:"+projectID
		actor.Details = map[string]any{"user": userID, "role": string(role)}
		return accounts.AuditTx(ctx, tx, actor)
	})
}

// RemoveProjectMember deletes userID's project row.
func (s *Store) RemoveProjectMember(ctx context.Context, projectID, userID string, actor accounts.AuditEntry) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM project_members WHERE project_id = ? AND user_id = ?`, projectID, userID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotAMember
		}
		actor.Action, actor.Target = "member.remove", "project:"+projectID
		actor.Details = map[string]any{"user": userID}
		return accounts.AuditTx(ctx, tx, actor)
	})
}

// ProjectBoards lists the ids of the project's live boards.
func (s *Store) ProjectBoards(ctx context.Context, projectID string) ([]string, error) {
	return s.strings(ctx, `SELECT id FROM boards WHERE project_id = ? AND deleted_at IS NULL`, projectID)
}

// AllBoards lists every live board id (user-wide kicks).
func (s *Store) AllBoards(ctx context.Context) ([]string, error) {
	return s.strings(ctx, `SELECT b.id FROM boards b JOIN projects p ON p.id = b.project_id WHERE b.deleted_at IS NULL AND p.archived_at IS NULL`)
}

func (s *Store) strings(ctx context.Context, q string, args ...any) ([]string, error) {
	rows, err := s.db.R.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// expireTx rewrites the board_members rows that edit links made once those
// links have expired, as a revoke does: a row with a prior_role goes back to
// it, any other row is deleted. Rows left behind by a revoked link (a
// redemption that raced the revoke) are rewritten the same way. With
// boardID and userID set it touches only
// that one row (RedeemEdit); empty, every expired row (the sweeper). It
// returns the pairs it changed.
func (s *Store) expireTx(ctx context.Context, tx *sql.Tx, boardID, userID string) ([]Pair, error) {
	q := `SELECT bm.board_id, bm.user_id, bm.via_link_id FROM board_members bm JOIN share_links l ON l.id = bm.via_link_id
		WHERE (l.revoked_at IS NOT NULL OR (l.expires_at IS NOT NULL AND l.expires_at <= ?))`
	args := []any{db.Millis(s.now())}
	if boardID != "" {
		q += ` AND bm.board_id = ? AND bm.user_id = ?`
		args = append(args, boardID, userID)
	}
	rows, err := tx.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	var (
		pairs []Pair
		links []string
	)
	for rows.Next() {
		var p Pair
		var l string
		if err := rows.Scan(&p.Board, &p.User, &l); err != nil {
			_ = rows.Close()
			return nil, err
		}
		pairs, links = append(pairs, p), append(links, l)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	now := db.Millis(s.now())
	for i, p := range pairs {
		if _, err := tx.ExecContext(ctx, `DELETE FROM board_members WHERE board_id = ? AND user_id = ? AND prior_role IS NULL`, p.Board, p.User); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE board_members SET role = prior_role, prior_role = NULL, via_link_id = NULL, updated_at = ?
			WHERE board_id = ? AND user_id = ?`, now, p.Board, p.User); err != nil {
			return nil, err
		}
		if err := accounts.AuditTx(ctx, tx, accounts.AuditEntry{Action: "link.expire", Target: "board:" + p.Board,
			Details: map[string]any{"link": links[i], "user": p.User}}); err != nil {
			return nil, err
		}
	}
	return pairs, nil
}

// ExpireEditLinks applies every expired edit link: the members who joined
// through it lose the role it gave them (docs/contracts.md, "Share links").
// It returns the (board, user) pairs whose rows changed, for kicks.
func (s *Store) ExpireEditLinks(ctx context.Context) ([]Pair, error) {
	var pairs []Pair
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		var err error
		pairs, err = s.expireTx(ctx, tx, "", "")
		return err
	})
	return pairs, err
}

// LiveViewLinks lists the ids of the board's view links that still work.
func (s *Store) LiveViewLinks(ctx context.Context, boardID string) ([]string, error) {
	return s.strings(ctx, `SELECT id FROM share_links WHERE board_id = ? AND kind = 'view' AND revoked_at IS NULL
		AND (expires_at IS NULL OR expires_at > ?)`, boardID, db.Millis(s.now()))
}
