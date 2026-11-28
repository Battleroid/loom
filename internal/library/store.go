package library

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Battleroid/loom/internal/db"
	"github.com/Battleroid/loom/internal/ids"
	"github.com/Battleroid/loom/internal/media"
)

// Item is one library row.
type Item struct {
	ID        string
	UserID    string
	Kind      string
	Source    string
	Title     string
	Summary   string // a link's post text or description
	Thumb     string
	URL       string
	URLKey    string // "" for none
	Node      Node
	UnfurlID  string // "" for none
	CreatedAt time.Time
	Boards    int    // live boards it was placed on
	MediaID   string // the library_media row, "" for none
	Size      int64  // the media file's bytes, 0 for none
	Mime      string
	W, H      int
}

// ItemJSON is an item as the API answers it (docs/contracts.md, "Library").
type ItemJSON struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Thumb     string `json:"thumb"`
	Source    string `json:"source"`
	URL       string `json:"url"`
	CreatedAt int64  `json:"createdAt"`
	Boards    int    `json:"boards"`
	Text      string `json:"text"`
	Size      int64  `json:"size"`
	Mime      string `json:"mime"`
}

// JSON is the client's view of it.
func (it *Item) JSON() ItemJSON {
	text := it.Node.str("caption")
	if text == "" && it.Kind == "note" {
		text = capRunes(it.Node.str("text"), 280)
	}
	if text == "" {
		text = it.Summary
	}
	return ItemJSON{ID: it.ID, Kind: it.Kind, Title: it.Title, Thumb: it.Thumb, Source: it.Source, URL: it.URL,
		CreatedAt: it.CreatedAt.UnixMilli(), Boards: it.Boards, Text: text, Size: it.Size, Mime: it.Mime}
}

// libMedia is a library_media row.
type libMedia struct {
	ID        string
	SHA       string
	Kind      string
	Mime      string
	Size      int64
	W, H      int
	Name      string
	ThumbMime string
}

func (m *libMedia) media() media.Media {
	return media.Media{SHA: m.SHA, Kind: m.Kind, Mime: m.Mime, Size: m.Size, W: m.W, H: m.H, Name: m.Name, ThumbMime: m.ThumbMime}
}

type store struct{ db *db.DB }

const itemCols = `li.id, li.user_id, li.kind, li.source, li.title, li.summary, li.thumb, li.url, COALESCE(li.url_key, ''), li.node,
	COALESCE(li.unfurl_id, ''), li.created_at,
	(SELECT count(*) FROM library_placements lp JOIN boards b ON b.id = lp.board_id
		JOIN projects p ON p.id = b.project_id WHERE lp.item_id = li.id AND b.deleted_at IS NULL AND p.archived_at IS NULL),
	COALESCE(lm.id, ''), COALESCE(lm.size, 0), COALESCE(lm.mime, ''), COALESCE(lm.w, 0), COALESCE(lm.h, 0)`

const itemFrom = ` FROM library_items li LEFT JOIN library_media lm ON lm.item_id = li.id`

func scanItem(sc interface{ Scan(...any) error }) (*Item, error) {
	var it Item
	var node string
	var created int64
	if err := sc.Scan(&it.ID, &it.UserID, &it.Kind, &it.Source, &it.Title, &it.Summary, &it.Thumb, &it.URL, &it.URLKey, &node,
		&it.UnfurlID, &created, &it.Boards, &it.MediaID, &it.Size, &it.Mime, &it.W, &it.H); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(node), &it.Node); err != nil || it.Node == nil {
		return nil, fmt.Errorf("library item %s: bad node: %v", it.ID, err)
	}
	it.CreatedAt = time.UnixMilli(created)
	return &it, nil
}

// get returns userID's item id, or nil: another user's item is the same as
// none.
func (s *store) get(ctx context.Context, userID, id string) (*Item, error) {
	if !ids.Valid(id) {
		return nil, nil
	}
	it, err := scanItem(s.db.R.QueryRowContext(ctx, `SELECT `+itemCols+itemFrom+` WHERE li.id = ? AND li.user_id = ?`, id, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return it, err
}

// byKey returns userID's link item for url_key, or nil.
func (s *store) byKey(ctx context.Context, userID, key string) (*Item, error) {
	it, err := scanItem(s.db.R.QueryRowContext(ctx, `SELECT `+itemCols+itemFrom+` WHERE li.user_id = ? AND li.url_key = ?`, userID, key))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return it, err
}

// media returns item's file, or nil.
func (s *store) media(ctx context.Context, userID, mediaID string) (*libMedia, error) {
	if !ids.Valid(mediaID) {
		return nil, nil
	}
	var m libMedia
	err := s.db.R.QueryRowContext(ctx, `SELECT lm.id, lm.sha256, lm.kind, lm.mime, lm.size, lm.w, lm.h, lm.name, lm.thumb_mime
		FROM library_media lm JOIN library_items li ON li.id = lm.item_id WHERE lm.id = ? AND li.user_id = ?`, mediaID, userID).
		Scan(&m.ID, &m.SHA, &m.Kind, &m.Mime, &m.Size, &m.W, &m.H, &m.Name, &m.ThumbMime)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &m, err
}

type querier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// used is what userID's library holds toward LOOM_MAX_LIBRARY_BYTES: the
// files of its items and the re-hosted assets of their private previews.
func used(ctx context.Context, q querier, userID string) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx, `SELECT
		COALESCE((SELECT SUM(lm.size) FROM library_media lm JOIN library_items li ON li.id = lm.item_id WHERE li.user_id = ?1), 0) +
		COALESCE((SELECT SUM(a.size) FROM unfurl_assets a WHERE a.unfurl_id IN (
			SELECT unfurl_id FROM library_items WHERE user_id = ?1 AND unfurl_id IS NOT NULL)), 0)`, userID).Scan(&n)
	return n, err
}

// errFull means the library would pass its quota.
var errFull = errors.New("library: quota exceeded")

// errDuplicate means the user already has a link item for the url_key.
var errDuplicate = errors.New("library: duplicate url")

// insert adds it (with lm, its file, when not nil) in one transaction,
// and fails with errFull when an item that takes space would pass maxBytes.
// A url_key the user already has is errDuplicate.
func (s *store) insert(ctx context.Context, it *Item, lm *libMedia, maxBytes int64, now time.Time) error {
	node, err := json.Marshal(it.Node)
	if err != nil {
		return err
	}
	var key any
	if it.URLKey != "" {
		key = it.URLKey
	}
	var unf any
	if it.UnfurlID != "" {
		unf = it.UnfurlID
	}
	it.CreatedAt = time.UnixMilli(now.UnixMilli())
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		if key != nil {
			var dup bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM library_items WHERE user_id = ? AND url_key = ?)`, it.UserID, key).Scan(&dup); err != nil {
				return err
			}
			if dup {
				return errDuplicate
			}
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO library_items (id, user_id, kind, source, title, summary, thumb, url, url_key, search, node, unfurl_id, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			it.ID, it.UserID, it.Kind, it.Source, it.Title, it.Summary, it.Thumb, it.URL, key, searchText(it), string(node), unf, db.Millis(now))
		if err != nil {
			return err
		}
		if lm != nil {
			if _, err := tx.ExecContext(ctx, `INSERT INTO library_media (id, item_id, sha256, kind, mime, size, w, h, name, thumb_mime, created_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, lm.ID, it.ID, lm.SHA, lm.Kind, lm.Mime, lm.Size, lm.W, lm.H, lm.Name, lm.ThumbMime, db.Millis(now)); err != nil {
				return err
			}
		}
		if lm == nil && it.UnfurlID == "" {
			return nil // a note takes no space
		}
		n, err := used(ctx, tx, it.UserID)
		if err != nil {
			return err
		}
		if n > maxBytes {
			return errFull
		}
		return nil
	})
}

func searchText(it *Item) string {
	parts := []string{it.Title, it.URL, it.Summary, it.Node.str("caption")}
	if it.Kind == "note" {
		parts = append(parts, it.Node.str("text"))
	}
	if it.Kind != "note" && it.Kind != "link" {
		parts = append(parts, it.Node.dataStr("name"))
	}
	return capRunes(strings.ToLower(strings.Join(parts, "\n")), 4000)
}

// remove deletes userID's item id and returns the shas its file used and
// its preview, or ok false when there is no such item.
func (s *store) remove(ctx context.Context, userID, id string) (shas []string, unfurlID string, ok bool, err error) {
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		shas, unfurlID, ok = nil, "", false
		var u sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT unfurl_id FROM library_items WHERE id = ? AND user_id = ?`, id, userID).Scan(&u)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		unfurlID = u.String
		rows, err := tx.QueryContext(ctx, `SELECT sha256 FROM library_media WHERE item_id = ?`, id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var sha string
			if err := rows.Scan(&sha); err != nil {
				_ = rows.Close()
				return err
			}
			shas = append(shas, sha)
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM library_items WHERE id = ? AND user_id = ?`, id, userID); err != nil {
			return err
		}
		ok = true
		return nil
	})
	return shas, unfurlID, ok, err
}

// placed records that item was placed on board.
func (s *store) placed(ctx context.Context, itemID, board string, now time.Time) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO library_placements (item_id, board_id, placed_at) VALUES (?, ?, ?)
			ON CONFLICT (item_id, board_id) DO UPDATE SET placed_at = excluded.placed_at`, itemID, board, db.Millis(now))
		return err
	})
}

// Filter narrows a listing.
type Filter struct {
	Q      string
	Kind   string // "" for any
	Unused bool
	Cursor string
	Limit  int
}

// cursor is "<createdAt ms>.<id>" in base64url: the last item of a page.
func encodeCursor(it *Item) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(it.CreatedAt.UnixMilli(), 10) + "." + it.ID))
}

func decodeCursor(c string) (int64, string, bool) {
	b, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return 0, "", false
	}
	ms, id, ok := strings.Cut(string(b), ".")
	n, err := strconv.ParseInt(ms, 10, 64)
	if !ok || err != nil || !ids.Valid(id) {
		return 0, "", false
	}
	return n, id, true
}

// errCursor means the cursor is not one this server wrote.
var errCursor = errors.New("library: bad cursor")

// list returns a page of userID's items, newest first, and the cursor of
// the next page ("" at the end).
func (s *store) list(ctx context.Context, userID string, f Filter) ([]*Item, string, error) {
	q := `SELECT ` + itemCols + itemFrom + ` WHERE li.user_id = ?`
	args := []any{userID}
	if f.Kind != "" {
		q += ` AND li.kind = ?`
		args = append(args, f.Kind)
	}
	if t := strings.TrimSpace(strings.ToLower(f.Q)); t != "" {
		for _, w := range strings.Fields(t) {
			q += ` AND instr(li.search, ?) > 0`
			args = append(args, w)
		}
	}
	if f.Unused {
		q += ` AND NOT EXISTS (SELECT 1 FROM library_placements lp JOIN boards b ON b.id = lp.board_id
			JOIN projects p ON p.id = b.project_id WHERE lp.item_id = li.id AND b.deleted_at IS NULL AND p.archived_at IS NULL)`
	}
	if f.Cursor != "" {
		ms, id, ok := decodeCursor(f.Cursor)
		if !ok {
			return nil, "", errCursor
		}
		q += ` AND (li.created_at < ? OR (li.created_at = ? AND li.id < ?))`
		args = append(args, ms, ms, id)
	}
	q += ` ORDER BY li.created_at DESC, li.id DESC LIMIT ?`
	args = append(args, f.Limit+1)
	rows, err := s.db.R.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = rows.Close() }()
	var out []*Item
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, it)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > f.Limit {
		out = out[:f.Limit]
		next = encodeCursor(out[len(out)-1])
	}
	return out, next, nil
}

// Board is a board the user may place items on.
type Board struct {
	ID, Name, Project string
}

// candidateBoards lists live boards the user may be able to edit (the
// handler confirms each with internal/access): their projects' boards and
// boards they are a member of; every board for a site admin.
func (s *store) candidateBoards(ctx context.Context, userID string, admin bool) ([]Board, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT b.id, b.name, p.name FROM boards b JOIN projects p ON p.id = b.project_id
		WHERE b.deleted_at IS NULL AND p.archived_at IS NULL AND (?2 OR p.owner_id = ?1
			OR EXISTS (SELECT 1 FROM project_members pm WHERE pm.project_id = p.id AND pm.user_id = ?1 AND pm.role IN ('editor', 'owner'))
			OR EXISTS (SELECT 1 FROM board_members bm WHERE bm.board_id = b.id AND bm.user_id = ?1))
		ORDER BY p.name COLLATE NOCASE, b.name COLLATE NOCASE LIMIT 500`, userID, admin)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Board
	for rows.Next() {
		var b Board
		if err := rows.Scan(&b.ID, &b.Name, &b.Project); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}
