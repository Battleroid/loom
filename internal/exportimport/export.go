package exportimport

import (
	"archive/zip"
	"compress/flate"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/Battleroid/loom/internal/db"
	"github.com/Battleroid/loom/internal/unfurl"
	"github.com/Battleroid/loom/internal/version"
	"github.com/Battleroid/loom/internal/web"
)

// ExportOptions shape an export.
type ExportOptions struct {
	// Permissions adds members and share-link metadata to the manifest.
	Permissions bool
	// StaleOK exports the last snapshot of a board whose newer edits could
	// not be flushed (the CLI's --stale-ok), instead of failing.
	StaleOK bool
	// Exporter is the user id of whoever exports (the HTTP caller). Their
	// own email is always written.
	Exporter string
	// Admin: the exporter is a site admin or the server operator (CLI).
	// Only then do the emails of the project's owner and members go into
	// the manifest. Anyone else's email is never written: authors are
	// whatever user ids a doc names, and an owner can add any account as a
	// member, so neither says the person agreed to share it (O2).
	Admin bool
}

// ErrSyncDown is the answer when a board has edits newer than its snapshot
// and the sidecar can't flush them.
var ErrSyncDown = web.Errorf(http.StatusServiceUnavailable, "Sync service unavailable; export would miss recent edits.")

type exportBoard struct {
	BoardMeta
	needsProject bool // a snapshot without projection_json
}

// ExportPlan is a project whose boards were flushed and checked; Write
// streams it.
type ExportPlan struct {
	s        *Service
	opts     ExportOptions
	project  ProjectMeta
	id       string
	boards   []exportBoard
	syncDown bool
}

// Slug is the project's slug (for the file name).
func (p *ExportPlan) Slug() string { return p.project.Slug }

// PrepareExport loads the project and flushes each board through the
// sidecar, failing before anything is written when an export would miss
// edits. projectID may be an id or (CLI) a slug.
func (s *Service) PrepareExport(ctx context.Context, projectID string, opts ExportOptions) (*ExportPlan, error) {
	p := &ExportPlan{s: s, opts: opts}
	var created int64
	err := s.d.DB.R.QueryRowContext(ctx, `SELECT id, name, slug, created_at FROM projects WHERE (id = ? OR slug = ?) AND archived_at IS NULL
		ORDER BY id = ? DESC LIMIT 1`, projectID, projectID, projectID).Scan(&p.id, &p.project.Name, &p.project.Slug, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, web.Errorf(http.StatusNotFound, "No such project.")
	}
	if err != nil {
		return nil, err
	}
	p.project.Created = created
	rows, err := s.d.DB.R.QueryContext(ctx, `SELECT id, name, slug, settings_json, created_at FROM boards
		WHERE project_id = ? AND deleted_at IS NULL ORDER BY created_at, rowid`, p.id)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var b exportBoard
		var settings string
		if err := rows.Scan(&b.ID, &b.Name, &b.Slug, &settings, &b.Created); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if !json.Valid([]byte(settings)) {
			settings = "{}"
		}
		b.Settings = json.RawMessage(settings)
		p.boards = append(p.boards, b)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range p.boards {
		if err := p.flush(ctx, &p.boards[i]); err != nil {
			return nil, err
		}
	}
	return p, nil
}

// flush asks the sidecar to persist the board, then checks that the stored
// snapshot holds every edit made before the flush.
func (p *ExportPlan) flush(ctx context.Context, b *exportBoard) error {
	s := p.s
	start := db.Millis(s.d.Now())
	var ferr error
	if p.syncDown {
		ferr = errors.New("sync down")
	} else {
		fctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		ferr = s.d.Sync.Flush(fctx, b.ID)
		cancel()
		if ferr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			s.d.Log.WarnContext(ctx, "export: flush failed", "board", b.ID, "err", ferr)
			p.syncDown = true
		}
	}
	var snapSeq, lastSeq int64
	var hasSnap, hasProj bool
	err := s.d.DB.R.QueryRowContext(ctx, `SELECT snapshot_seq, last_seq, snapshot IS NOT NULL, projection_json IS NOT NULL FROM board_docs WHERE board_id = ?`, b.ID).
		Scan(&snapSeq, &lastSeq, &hasSnap, &hasProj)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // never opened: an empty board
	}
	if err != nil {
		return err
	}
	b.needsProject = hasSnap && !hasProj
	if ferr != nil {
		if lastSeq > snapSeq && !p.opts.StaleOK {
			return ErrSyncDown
		}
		if b.needsProject {
			return web.Errorf(http.StatusServiceUnavailable, "Sync service unavailable; board “%s” can't be read without it.", b.Name)
		}
		return nil
	}
	if lastSeq > snapSeq && !p.opts.StaleOK {
		// The flush is a no-op for a doc the sidecar has not loaded, so
		// updates stored before the flush and still past the snapshot
		// were never compacted (a crash). Later ones are edits made after
		// the export started.
		var stale bool
		if err := s.d.DB.R.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM board_doc_updates WHERE board_id = ? AND seq > ? AND created_at <= ?)`,
			b.ID, snapSeq, start).Scan(&stale); err != nil {
			return err
		}
		if stale {
			return web.Errorf(http.StatusServiceUnavailable, "Board “%s” has edits the sync service has not loaded yet. Open the board, then export again.", b.Name)
		}
	}
	return nil
}

// zipOut writes entries and records each one's size and sha256.
type zipOut struct {
	zw    *zip.Writer
	files []FileEntry
	mod   time.Time
}

type counter struct{ n int64 }

func (c *counter) Write(p []byte) (int, error) { c.n += int64(len(p)); return len(p), nil }

func (z *zipOut) add(name string, method uint16, write func(io.Writer) error) error {
	fw, err := z.zw.CreateHeader(&zip.FileHeader{Name: name, Method: method, Modified: z.mod})
	if err != nil {
		return err
	}
	h := sha256.New()
	c := &counter{}
	if err := write(io.MultiWriter(fw, h, c)); err != nil {
		return err
	}
	z.files = append(z.files, FileEntry{Path: name, Size: c.n, SHA256: hex.EncodeToString(h.Sum(nil))})
	return nil
}

// addBytes writes an in-memory entry. A large entry that deflates past the
// importer's ratio limit (a long, repetitive doc) is stored instead, so
// the zip-bomb check never refuses an archive this server wrote.
func (z *zipOut) addBytes(name string, method uint16, b []byte) error {
	if method == zip.Deflate && len(b) > ratioFloor {
		c := &counter{}
		fw, err := flate.NewWriter(c, flate.DefaultCompression)
		if err != nil {
			return err
		}
		_, _ = fw.Write(b)
		_ = fw.Close()
		if int64(len(b)) > maxRatio/2*c.n { // margin: zip may use another level
			method = zip.Store
		}
	}
	return z.add(name, method, func(w io.Writer) error { _, err := w.Write(b); return err })
}

func (z *zipOut) addFile(name, path string) error {
	return z.add(name, zip.Store, func(w io.Writer) error {
		f, err := os.Open(path) // #nosec G304 -- a path built from ids and shas we stored
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		_, err = io.Copy(w, f)
		return err
	})
}

func jsonBytes(v any) ([]byte, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// Write streams the archive to w. Entries come in a fixed order: each
// board's doc.json and doc.bin (in manifest order), media.json, media/*
// by id, unfurls.json, unfurl-assets/* by id, and manifest.json last.
func (p *ExportPlan) Write(ctx context.Context, w io.Writer) error {
	s := p.s
	now := s.d.Now()
	z := &zipOut{zw: zip.NewWriter(w), mod: now.UTC().Truncate(time.Second)}
	authors := map[string]bool{}
	mediaRefs := map[string]bool{}
	unfurlRefs := map[string]bool{}
	boardIDs := map[string]bool{}

	for _, b := range p.boards {
		boardIDs[b.ID] = true
		if err := ctx.Err(); err != nil {
			return err
		}
		var state []byte
		var proj sql.NullString
		err := s.d.DB.R.QueryRowContext(ctx, `SELECT snapshot, projection_json FROM board_docs WHERE board_id = ?`, b.ID).Scan(&state, &proj)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		projection := []byte(proj.String)
		if !proj.Valid {
			if state != nil {
				pj, _, err := s.d.Sync.Project(ctx, state)
				if err != nil {
					return fmt.Errorf("export: project board %s: %w", b.ID, err)
				}
				projection = pj
			} else {
				projection = []byte(`{"schema":1,"meta":{"schema":1},"nodes":{},"edges":{}}`)
			}
		}
		// Read tolerantly: a value of an unexpected type is skipped, never
		// a reason to abort a download that has already started.
		var doc struct {
			Nodes map[string]any `json:"nodes"`
			Edges map[string]any `json:"edges"`
		}
		if err := json.Unmarshal(projection, &doc); err != nil {
			return fmt.Errorf("export: board %s projection: %w", b.ID, err)
		}
		for _, v := range doc.Nodes {
			n, _ := v.(map[string]any)
			authors[str(n["by"])] = true
			data, _ := n["data"].(map[string]any)
			if id := str(data["mediaId"]); id != "" {
				mediaRefs[id] = true
			}
			if id := str(data["unfurlId"]); id != "" {
				unfurlRefs[id] = true
			}
		}
		for _, v := range doc.Edges {
			e, _ := v.(map[string]any)
			authors[str(e["by"])] = true
		}
		if err := z.addBytes("boards/"+b.ID+"/doc.json", zip.Deflate, projection); err != nil {
			return err
		}
		if state != nil {
			if err := z.addBytes("boards/"+b.ID+"/doc.bin", zip.Deflate, state); err != nil {
				return err
			}
		}
	}

	// Media: rows on the project's boards that some doc references.
	var mediaRows []MediaMeta
	if len(mediaRefs) > 0 {
		rows, err := s.d.DB.R.QueryContext(ctx, `SELECT m.id, m.board_id, m.kind, m.mime, m.size, m.w, m.h, m.name, m.sha256
			FROM media m JOIN boards b ON b.id = m.board_id WHERE b.project_id = ? AND b.deleted_at IS NULL ORDER BY m.id`, p.id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var m MediaMeta
			if err := rows.Scan(&m.ID, &m.Board, &m.Kind, &m.Mime, &m.Size, &m.W, &m.H, &m.Name, &m.SHA256); err != nil {
				_ = rows.Close()
				return err
			}
			if mediaRefs[m.ID] {
				mediaRows = append(mediaRows, m)
			}
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}
	if mediaRows == nil {
		mediaRows = []MediaMeta{}
	}
	mj, err := jsonBytes(mediaRows)
	if err != nil {
		return err
	}
	if err := z.addBytes(mediaJSON, zip.Deflate, mj); err != nil {
		return err
	}
	for _, m := range mediaRows {
		if err := z.addFile("media/"+m.ID, s.d.Media.BlobPath(m.SHA256)); err != nil {
			return fmt.Errorf("export: media %s: %w", m.ID, err)
		}
	}

	// Unfurls the docs reference, and their assets.
	unfurls := []UnfurlMeta{}
	refIDs := sortedKeys(unfurlRefs)
	for _, id := range refIDs {
		var u UnfurlMeta
		var js string
		err := s.d.DB.R.QueryRowContext(ctx, `SELECT id, url, provider, status, json, fetched_at, expires_at FROM unfurls WHERE id = ?`, id).
			Scan(&u.ID, &u.URL, &u.Provider, &u.Status, &js, &u.FetchedAt, &u.ExpiresAt)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		u.JSON = json.RawMessage(js)
		rows, err := s.d.DB.R.QueryContext(ctx, `SELECT id, kind, mime, size, w, h, sha256, source_url FROM unfurl_assets WHERE unfurl_id = ? ORDER BY id`, id)
		if err != nil {
			return err
		}
		u.Assets = []AssetMeta{}
		for rows.Next() {
			var a AssetMeta
			if err := rows.Scan(&a.ID, &a.Kind, &a.Mime, &a.Size, &a.W, &a.H, &a.SHA256, &a.Source); err != nil {
				_ = rows.Close()
				return err
			}
			u.Assets = append(u.Assets, a)
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		unfurls = append(unfurls, u)
	}
	uj, err := jsonBytes(unfurls)
	if err != nil {
		return err
	}
	if err := z.addBytes(unfurlsJSON, zip.Deflate, uj); err != nil {
		return err
	}
	var assets []string
	for _, u := range unfurls {
		for _, a := range u.Assets {
			assets = append(assets, a.ID)
		}
	}
	sort.Strings(assets)
	for _, id := range assets {
		if err := z.addFile("unfurl-assets/"+id, unfurl.AssetPath(s.d.Cfg.FilesDir, id)); err != nil {
			return fmt.Errorf("export: unfurl asset %s: %w", id, err)
		}
	}

	m := Manifest{
		Format: Format, ExportedAt: db.Millis(now),
		Source:  Source{Version: version.Version, Host: s.d.Cfg.PublicURL.Host},
		Project: p.project,
		Boards:  make([]BoardMeta, 0, len(p.boards)),
		Files:   z.files,
	}
	for _, b := range p.boards {
		m.Boards = append(m.Boards, b.BoardMeta)
	}
	delete(authors, "")
	if m.Users, err = p.users(ctx, sortedKeys(authors)); err != nil {
		return err
	}
	if p.opts.Permissions {
		if err := p.permissions(ctx, &m, boardIDs); err != nil {
			return err
		}
	}
	mb, err := jsonBytes(m)
	if err != nil {
		return err
	}
	fw, err := z.zw.CreateHeader(&zip.FileHeader{Name: manifestName, Method: zip.Deflate, Modified: z.mod})
	if err != nil {
		return err
	}
	if _, err := fw.Write(mb); err != nil {
		return err
	}
	return z.zw.Close()
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (p *ExportPlan) users(ctx context.Context, ids []string) ([]UserMeta, error) {
	out := []UserMeta{}
	for _, id := range ids {
		var u UserMeta
		var email, display sql.NullString
		err := p.s.d.DB.R.QueryRowContext(ctx, `SELECT id, username, display_name, email FROM users WHERE id = ?`, id).Scan(&u.ID, &u.Username, &display, &email)
		if errors.Is(err, sql.ErrNoRows) {
			continue // a deleted account: the node's author becomes ""
		}
		if err != nil {
			return nil, err
		}
		u.DisplayName = display.String
		if ok, err := p.mayShowEmail(ctx, u.ID); err != nil {
			return nil, err
		} else if ok {
			u.Email = email.String
		}
		out = append(out, u)
	}
	return out, nil
}

// mayShowEmail is the email rule (O2): the exporter's own, and, for a site
// admin or the CLI, that of the project's owner and of its project and
// board members (not link guests). Everyone else ships username and
// display name only.
func (p *ExportPlan) mayShowEmail(ctx context.Context, userID string) (bool, error) {
	if userID != "" && userID == p.opts.Exporter {
		return true, nil
	}
	if !p.opts.Admin {
		return false, nil
	}
	var ok bool
	err := p.s.d.DB.R.QueryRowContext(ctx, `SELECT
		EXISTS (SELECT 1 FROM projects WHERE id = ?1 AND owner_id = ?2) OR
		EXISTS (SELECT 1 FROM project_members WHERE project_id = ?1 AND user_id = ?2) OR
		EXISTS (SELECT 1 FROM board_members bm JOIN boards b ON b.id = bm.board_id
			WHERE b.project_id = ?1 AND b.deleted_at IS NULL AND bm.user_id = ?2 AND `+exportedBoardRole+` != '')`, p.id, userID).Scan(&ok)
	return ok, err
}

func (p *ExportPlan) permissions(ctx context.Context, m *Manifest, boards map[string]bool) error {
	db := p.s.d.DB.R
	m.Members = &MembersMeta{Project: []MemberMeta{}, Boards: []MemberMeta{}}
	scan := func(q string, args []any, into *[]MemberMeta, withBoard bool) error {
		rows, err := db.QueryContext(ctx, q, args...)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var mm MemberMeta
			var uid string
			var display, email sql.NullString
			dst := []any{&uid, &mm.Username, &display, &email, &mm.Role}
			if withBoard {
				dst = append(dst, &mm.Board)
			}
			if err := rows.Scan(dst...); err != nil {
				return err
			}
			mm.DisplayName = display.String
			if p.opts.Admin || uid == p.opts.Exporter { // members are the owner's pick, not their own (O2)
				mm.Email = email.String
			}
			if !withBoard || boards[mm.Board] {
				*into = append(*into, mm)
			}
		}
		return rows.Err()
	}
	if err := scan(`SELECT u.id, u.username, u.display_name, u.email, pm.role FROM project_members pm JOIN users u ON u.id = pm.user_id
		WHERE pm.project_id = ? ORDER BY u.username`, []any{p.id}, &m.Members.Project, false); err != nil {
		return err
	}
	if err := scan(`SELECT u.id, u.username, u.display_name, u.email, `+exportedBoardRole+`, bm.board_id FROM board_members bm JOIN users u ON u.id = bm.user_id
		JOIN boards b ON b.id = bm.board_id WHERE b.project_id = ? AND `+exportedBoardRole+` != '' ORDER BY bm.board_id, u.username`, []any{p.id}, &m.Members.Boards, true); err != nil {
		return err
	}
	rows, err := db.QueryContext(ctx, `SELECT l.board_id, l.kind, l.label, l.created_at, l.expires_at, l.last_used_at, l.uses FROM share_links l
		JOIN boards b ON b.id = l.board_id WHERE b.project_id = ? AND l.revoked_at IS NULL ORDER BY l.board_id, l.created_at`, p.id)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	m.Links = []LinkMeta{}
	for rows.Next() {
		var l LinkMeta
		var exp, used sql.NullInt64
		if err := rows.Scan(&l.Board, &l.Kind, &l.Label, &l.Created, &exp, &used, &l.Uses); err != nil {
			return err
		}
		if exp.Valid {
			l.Expires = &exp.Int64
		}
		if used.Valid {
			l.LastUsed = &used.Int64
		}
		if boards[l.Board] {
			m.Links = append(m.Links, l)
		}
	}
	return rows.Err()
}

func humanSize(n int64) string {
	units := []string{"bytes", "KiB", "MiB", "GiB", "TiB"}
	f := float64(n)
	i := 0
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	return strings.TrimSuffix(strings.TrimSuffix(fmt.Sprintf("%.1f", f), "0"), ".") + " " + units[i]
}

// exportedBoardRole is the role a board_members row (bm) is exported with:
// the role it grants without any edit link. A row an edit link made or
// upgraded (via_link_id set, or prior_role kept for when the grant ends)
// exports its prior_role, or nothing, whether the link is live, expired or
// revoked; the share sweeper rewrites such rows the same way, and
// access.BoardMemberRoleSQL already treats a dead link's row so. Links are
// never re-created on import, so neither is what they granted.
const exportedBoardRole = `(CASE WHEN bm.via_link_id IS NOT NULL OR bm.prior_role IS NOT NULL THEN coalesce(bm.prior_role, '') ELSE bm.role END)`
