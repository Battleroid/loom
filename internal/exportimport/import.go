package exportimport

import (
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
	"path/filepath"
	"strings"

	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/boards"
	"github.com/Battleroid/loom/internal/db"
	"github.com/Battleroid/loom/internal/ids"
	"github.com/Battleroid/loom/internal/media"
	"github.com/Battleroid/loom/internal/unfurl"
	"github.com/Battleroid/loom/internal/web"
)

// Importer is who an import is for: the new project's owner.
type Importer struct {
	ID    string
	Actor accounts.AuditEntry // the audit actor (accounts.Actor or CLIActor)
}

func actor(r *http.Request) accounts.AuditEntry { return accounts.Actor(r) }

// ImportOptions shape an import.
type ImportOptions struct {
	// AddMembers adds the export's members (?include=permissions) who
	// match a local account, with their exported roles. Off by default:
	// they are only offered in the result.
	AddMembers bool
}

// ImportResult is what POST /api/import answers with.
type ImportResult struct {
	Project ImportedProject `json:"project"`
	Boards  []ImportedBoard `json:"boards"`
	Media   int             `json:"media"`
	Unfurls int             `json:"unfurls"`
	// DroppedEdges counts edges whose end node was missing from the doc
	// (docschema.fromJSON drops them the same way).
	DroppedEdges int             `json:"droppedEdges"`
	Authors      AuthorCount     `json:"authors"`
	Members      []OfferedMember `json:"members"`
	Links        []LinkMeta      `json:"links"`
}

// ImportedProject is the new project.
type ImportedProject struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
	URL  string `json:"url"`
}

// ImportedBoard is one new board; Source is its id in the export.
type ImportedBoard struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	URL    string `json:"url"`
	Source string `json:"source"`
}

// AuthorCount says how many of the export's authors matched a local account.
type AuthorCount struct {
	Matched   int `json:"matched"`
	Unmatched int `json:"unmatched"`
}

// OfferedMember is a member of the exported project or one of its boards.
type OfferedMember struct {
	Board       string     `json:"board"` // new board id; "" for the project
	Username    string     `json:"username"`
	DisplayName string     `json:"displayName"`
	Role        string     `json:"role"`
	Local       *LocalUser `json:"local"` // the matching account here, or null
	Added       bool       `json:"added"`
}

// LocalUser is an account on this server.
type LocalUser struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	// MatchedBy is always "email": only an email match against the importer
	// or an active account sharing a project with them counts (matchUser).
	MatchedBy string `json:"matchedBy"`
}

type stagedAsset struct {
	unfurl.Asset
	tmp    string
	placed string
}

type newUnfurl struct {
	id, key, url, provider, status string
	json                           []byte
	fetchedAt                      int64
	assets                         []*stagedAsset
}

type newBoard struct {
	src        BoardMeta
	id         string
	state      []byte
	projection []byte
	refs       []ref
	dropped    int
}

type ref struct{ kind, id string }

// Import reads the export at zipPath and creates it as a new project owned
// by who. Nothing is written unless the whole archive is valid, and a
// failure at any step leaves nothing behind.
func (s *Service) Import(ctx context.Context, zipPath string, who Importer, opts ImportOptions) (*ImportResult, error) {
	a, err := openArchive(zipPath, 2*s.d.MaxImport)
	if err != nil {
		return nil, err
	}
	defer func() { _ = a.Close() }()
	m := &a.manifest

	// Quota, before any bytes are staged.
	perBoard := map[string]int64{}
	for _, md := range a.media {
		perBoard[md.Board] += md.Size
		if s.d.Cfg.MaxBoardBytes > 0 && perBoard[md.Board] > s.d.Cfg.MaxBoardBytes {
			return nil, web.Errorf(http.StatusRequestEntityTooLarge, "A board in this export has more than %s of media, the most this server keeps per board.", humanSize(s.d.Cfg.MaxBoardBytes))
		}
	}

	rm := &remap{authors: map[string]string{}, media: map[string]string{}, unfurls: map[string]string{}}
	res := &ImportResult{Boards: []ImportedBoard{}, Members: []OfferedMember{}, Links: []LinkMeta{}}

	// Authors: by email only, among the importer and the active accounts
	// that already share a project with them; else "" (an imported user).
	for _, u := range m.Users {
		if local, err := s.matchUser(ctx, u.Email, who.ID); err != nil {
			return nil, err
		} else if local != nil {
			rm.authors[u.ID] = local.ID
		}
	}

	// Media: staged exactly like uploads.
	var staged []*media.Staged
	defer func() {
		for _, st := range staged {
			st.Discard()
		}
	}()
	stagedByID := map[string]*media.Staged{}
	for _, md := range a.media {
		r, closer, err := a.Open("media/" + md.ID)
		if err != nil {
			return nil, err
		}
		st, err := s.d.Media.Stage(ctx, r, md.Name, md.Size)
		closer()
		if err != nil {
			if errors.Is(err, media.ErrStageTooLarge) || errors.Is(err, media.ErrStageEmpty) {
				return nil, bad("media %q has the wrong size.", md.ID)
			}
			return nil, readErr("media/"+md.ID, err)
		}
		staged = append(staged, st)
		stagedByID[md.ID] = st
		rm.media[md.ID] = ids.New()
	}

	// Unfurls: reuse this server's preview of the same URL, else a new row.
	var unfurls []*newUnfurl
	defer func() {
		for _, u := range unfurls {
			for _, as := range u.assets {
				if as.placed == "" {
					_ = os.Remove(as.tmp)
				}
			}
		}
	}()
	for _, u := range a.unfurls {
		nu, local, err := s.stageUnfurl(ctx, a, u)
		if err != nil {
			return nil, err
		}
		if nu != nil {
			unfurls = append(unfurls, nu)
			rm.unfurls[u.ID] = nu.id
		} else {
			rm.unfurls[u.ID] = local
		}
	}
	// New previews' assets count toward the boards that show them; any board
	// may show them all, so together they must fit one board (C3).
	var ubytes int64
	for _, u := range unfurls {
		for _, as := range u.assets {
			ubytes += as.Size
		}
	}
	var most int64
	for _, n := range perBoard {
		most = max(most, n)
	}
	if s.d.Cfg.MaxBoardBytes > 0 && most+ubytes > s.d.Cfg.MaxBoardBytes {
		return nil, web.Errorf(http.StatusRequestEntityTooLarge, "A board in this export has more than %s of media and link previews, the most this server keeps per board.", humanSize(s.d.Cfg.MaxBoardBytes))
	}

	// Docs: validate, rewrite, and build the Yjs state through the sidecar.
	minted := map[string]bool{}
	for _, id := range rm.media {
		minted["media:"+id] = true
	}
	for _, id := range rm.unfurls {
		minted["unfurl:"+id] = true
	}
	authorsSeen := map[string]bool{}
	var nbs []*newBoard
	for _, b := range m.Boards {
		nb, err := s.buildBoard(ctx, a, b, rm, minted, authorsSeen)
		if err != nil {
			return nil, err
		}
		nbs = append(nbs, nb)
		res.DroppedEdges += nb.dropped
	}
	for id := range authorsSeen {
		if rm.authors[id] != "" {
			res.Authors.Matched++
		} else {
			res.Authors.Unmatched++
		}
	}
	// doc.bin is kept for disaster recovery only, but its sha is checked too.
	for _, b := range m.Boards {
		name := "boards/" + b.ID + "/doc.bin"
		if a.files[name] == nil {
			continue
		}
		r, closer, err := a.Open(name)
		if err != nil {
			return nil, err
		}
		_, err = io.Copy(io.Discard, r)
		closer()
		if err != nil {
			return nil, readErr(name, err)
		}
	}

	// Members are offered, and added only when asked.
	boardIDs := map[string]string{}
	for _, nb := range nbs {
		boardIDs[nb.src.ID] = nb.id
	}
	if m.Members != nil {
		for _, list := range [][]MemberMeta{m.Members.Project, m.Members.Boards} {
			for _, mm := range list {
				nb := ""
				if mm.Board != "" {
					if nb = boardIDs[mm.Board]; nb == "" {
						continue
					}
				}
				role := mm.Role
				if role != "viewer" && role != "editor" && role != "owner" {
					continue
				}
				om := OfferedMember{Board: nb, Username: mm.Username, DisplayName: mm.DisplayName, Role: role}
				local, err := s.matchUser(ctx, mm.Email, who.ID)
				if err != nil {
					return nil, err
				}
				if local != nil {
					om.Local = local
					om.Added = opts.AddMembers && local.ID != who.ID
				}
				res.Members = append(res.Members, om)
			}
		}
	}
	for _, l := range m.Links {
		if nb := boardIDs[l.Board]; nb != "" {
			l.Board = nb
			res.Links = append(res.Links, l)
		}
	}

	// One transaction, then the files.
	projectID := ids.New()
	err = s.d.Media.Adopt(staged, func() error {
		return s.d.DB.Tx(ctx, func(tx *sql.Tx) error {
			return s.commitTx(ctx, tx, who, projectID, m, a.media, stagedByID, rm, unfurls, nbs, res)
		})
	})
	if err != nil {
		if s.projectExists(projectID) {
			s.undo(projectID, unfurls, staged)
		}
		return nil, err
	}
	for _, u := range unfurls {
		for _, as := range u.assets {
			dst := unfurl.AssetPath(s.d.Cfg.FilesDir, as.ID)
			if err := os.MkdirAll(filepath.Dir(dst), 0o750); err == nil {
				err = os.Rename(as.tmp, dst)
			}
			if err != nil {
				s.undo(projectID, unfurls, staged)
				return nil, fmt.Errorf("import: place unfurl asset: %w", err)
			}
			as.placed = dst
		}
	}
	res.Media, res.Unfurls = len(a.media), len(a.unfurls)
	return res, nil
}

func (s *Service) projectExists(id string) bool {
	var ok bool
	_ = s.d.DB.R.QueryRow(`SELECT EXISTS (SELECT 1 FROM projects WHERE id = ?)`, id).Scan(&ok)
	return ok
}

// undo deletes what a committed import wrote, after a later step failed.
func (s *Service) undo(projectID string, unfurls []*newUnfurl, staged []*media.Staged) {
	ctx := context.Background()
	err := s.d.DB.Tx(ctx, func(tx *sql.Tx) error {
		for _, u := range unfurls {
			if _, err := tx.ExecContext(ctx, `DELETE FROM unfurls WHERE id = ?`, u.id); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM projects WHERE id = ?`, projectID)
		return err
	})
	if err != nil {
		s.d.Log.Error("import: undo failed", "project", projectID, "err", err)
		return
	}
	s.d.Media.Unplace(staged)
	for _, u := range unfurls {
		for _, as := range u.assets {
			if as.placed != "" {
				_ = os.Remove(as.placed)
				as.placed = ""
			}
		}
	}
}

// matchUser finds the local account an exported person is (O2): by email
// only, never a username alone (anyone can claim one), and only an active
// account that is the importer or already shares a project with them (as
// owner or member). Anyone else is unmatched, whether or not the address
// has an account here, so an import is no email oracle.
func (s *Service) matchUser(ctx context.Context, email, importer string) (*LocalUser, error) {
	email = strings.TrimSpace(email)
	if email == "" {
		return nil, nil
	}
	u := LocalUser{MatchedBy: "email"}
	err := s.d.DB.R.QueryRowContext(ctx, `SELECT u.id, u.username FROM users u WHERE u.email = ?1 AND u.status = 'active' AND (u.id = ?2 OR EXISTS (
		SELECT 1 FROM projects p WHERE p.archived_at IS NULL
			AND (p.owner_id = ?2 OR EXISTS (SELECT 1 FROM project_members m WHERE m.project_id = p.id AND m.user_id = ?2))
			AND (p.owner_id = u.id OR EXISTS (SELECT 1 FROM project_members m WHERE m.project_id = p.id AND m.user_id = u.id))))`,
		email, importer).Scan(&u.ID, &u.Username)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

// stageUnfurl maps one exported unfurl: to this server's row for the same
// URL (local != ""), or to a new row whose assets are checked and staged.
func (s *Service) stageUnfurl(ctx context.Context, a *archive, u UnfurlMeta) (nu *newUnfurl, local string, err error) {
	t, cerr := unfurl.Classify(u.URL)
	if cerr != nil {
		return nil, "", bad("unfurl %q has an invalid URL.", u.ID)
	}
	if u.Status != unfurl.StatusOK && u.Status != unfurl.StatusFailed {
		return nil, "", bad("unfurl %q has an unknown status.", u.ID)
	}
	key := unfurl.URLKey(t)
	err = s.d.DB.R.QueryRowContext(ctx, `SELECT id FROM unfurls WHERE url_key = ? AND imported = 0`, key).Scan(&local)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, "", err
	}
	var data unfurl.Unfurl
	if err := json.Unmarshal(u.JSON, &data); err != nil {
		return nil, "", bad("unfurl %q has a malformed preview.", u.ID)
	}
	// A new row is private to the importing boards (O1): its url_key can
	// never equal a cache key, so it never answers POST /api/unfurl, is
	// never refreshed in place, and a failed refresh never falls back to it.
	nid := ids.New()
	cur := &newUnfurl{id: nid, key: unfurl.PrivateKey(nid), url: t.URL, provider: t.Provider, status: u.Status, fetchedAt: max(0, min(u.FetchedAt, db.Millis(s.d.Now())))}
	defer func() {
		if err != nil || local != "" {
			for _, sa := range cur.assets {
				_ = os.Remove(sa.tmp)
			}
		}
	}()
	// Everything is checked even when this server keeps its own preview of
	// the URL: a bad archive is refused whatever is already here.
	amap := map[string]string{}
	// A fetch keeps at most 4 media, their posters and an icon, within the
	// per-preview budget; an archive gets no more (C3).
	if len(u.Assets) > 9 {
		return nil, "", bad("unfurl %q has more assets than a preview may.", u.ID)
	}
	var total int64
	for _, as := range u.Assets {
		if total += as.Size; total > unfurl.MaxAssetTotal+s.d.Cfg.MaxUnfurlVideo {
			return nil, "", bad("unfurl %q has more bytes than a preview may.", u.ID)
		}
		name := "unfurl-assets/" + as.ID
		if as.Kind != "image" && as.Kind != "video" && as.Kind != "icon" {
			return nil, "", bad("unfurl asset %q has an unknown kind.", as.ID)
		}
		// The same caps as a fetch (C3): an image or icon, or the one video.
		limit := int64(unfurl.MaxAssetImage)
		if as.Kind == "video" {
			limit = max(s.d.Cfg.MaxUnfurlVideo, limit)
		}
		b, err := a.readVerified(a.files[name], min(limit, maxAsset))
		if err != nil {
			return nil, "", err
		}
		mime, w, h := unfurl.SniffAsset(as.Kind, b)
		if mime == "" {
			return nil, "", bad("unfurl asset %q is not a picture or video loom hosts.", as.ID)
		}
		if as.Kind == "video" {
			w, h = max(0, min(as.W, 20000)), max(0, min(as.H, 20000))
		}
		sa := &stagedAsset{Asset: unfurl.Asset{ID: ids.New(), UnfurlID: cur.id, Kind: as.Kind, Mime: mime, Size: int64(len(b)), W: w, H: h,
			SHA256: sha256Hex(b), Source: capRunes(as.Source, 2048)}} // the bytes' own hash, never the archive's claim (O1, O6)
		amap[as.ID] = sa.ID
		if local != "" {
			continue // this server keeps its own copy
		}
		if err := os.MkdirAll(s.udir, 0o750); err != nil {
			return nil, "", err
		}
		f, err := os.CreateTemp(s.udir, "imp-*")
		if err != nil {
			return nil, "", err
		}
		sa.tmp = f.Name()
		cur.assets = append(cur.assets, sa)
		_, werr := f.Write(b)
		if err := errors.Join(werr, f.Close()); err != nil {
			return nil, "", err
		}
	}
	mapURL := func(v string) (string, error) {
		if v == "" {
			return "", nil
		}
		id, ok := strings.CutPrefix(v, "/u/")
		if nid := amap[id]; ok && nid != "" {
			return unfurl.AssetURL(nid), nil
		}
		return "", bad("unfurl %q points at a file the export does not hold.", u.ID)
	}
	out := data
	out.ID, out.URL, out.Provider = cur.id, t.URL, t.Provider
	out.Media = []unfurl.Media{}
	for _, md := range data.Media {
		if md.Kind != "image" && md.Kind != "video" {
			return nil, "", bad("unfurl %q has an unknown media kind.", u.ID)
		}
		var nm unfurl.Media
		nm.Kind, nm.W, nm.H = md.Kind, max(0, min(md.W, 20000)), max(0, min(md.H, 20000))
		if nm.URL, err = mapURL(md.URL); err != nil {
			return nil, "", err
		}
		if nm.Poster, err = mapURL(md.Poster); err != nil {
			return nil, "", err
		}
		out.Media = append(out.Media, nm)
	}
	if out.Thumb, err = mapURL(data.Thumb); err != nil {
		return nil, "", err
	}
	if out.Icon, err = mapURL(data.Icon); err != nil {
		return nil, "", err
	}
	// The live player comes from the URL, never from the archive (only the
	// CSP's frame-src origins ever appear there).
	e := unfurl.EmbedFor(t)
	if e != nil && data.Embed != nil && data.Embed.Src == e.Src {
		if data.Embed.Aspect > 0 && data.Embed.Aspect < 10 {
			e.Aspect = data.Embed.Aspect
		}
		if data.Embed.Height > 0 && data.Embed.Height < 5000 {
			e.Height = data.Embed.Height
		}
	}
	out.Embed = e
	out.Title, out.Author, out.SiteName = capRunes(out.Title, 500), capRunes(out.Author, 200), capRunes(out.SiteName, 200)
	out.Description, out.Text = capRunes(out.Description, 4000), capRunes(out.Text, 8000)
	if out.AuthorURL != "" && !httpURL.MatchString(out.AuthorURL) {
		out.AuthorURL = ""
	}
	out.AuthorURL = capRunes(out.AuthorURL, 2048)
	if cur.json, err = json.Marshal(out); err != nil {
		return nil, "", err
	}
	if local != "" {
		return nil, local, nil
	}
	return cur, "", nil
}

func capRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// buildBoard validates and rewrites one doc.json, then has the sidecar
// encode it and project the state back (so projection_json and doc_refs
// are exactly what the sidecar's next snapshot would write).
func (s *Service) buildBoard(ctx context.Context, a *archive, b BoardMeta, rm *remap, minted, authorsSeen map[string]bool) (*newBoard, error) {
	name := "boards/" + b.ID + "/doc.json"
	raw, err := a.readVerified(a.files[name], maxDocJSON)
	if err != nil {
		return nil, err
	}
	d, err := parseDoc(raw)
	if err != nil {
		return nil, bad("the doc of board “%s” %s.", capRunes(b.Name, 80), err)
	}
	d.authorsOf(authorsSeen)
	d.rewrite(rm)
	pj, err := d.marshal()
	if err != nil {
		return nil, err
	}
	state, err := s.d.Sync.Encode(ctx, pj)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		s.d.Log.WarnContext(ctx, "import: encode failed", "err", err)
		return nil, web.Errorf(http.StatusServiceUnavailable, "Sync service unavailable; the boards can't be rebuilt without it. Try again later.")
	}
	if len(state) > maxDocState {
		return nil, bad("board “%s” is larger than a board may be.", capRunes(b.Name, 80))
	}
	proj, refs, err := s.d.Sync.Project(ctx, state)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, web.Errorf(http.StatusServiceUnavailable, "Sync service unavailable; the boards can't be rebuilt without it. Try again later.")
	}
	var back struct {
		Nodes map[string]json.RawMessage `json:"nodes"`
		Edges map[string]json.RawMessage `json:"edges"`
	}
	if err := json.Unmarshal(proj, &back); err != nil || len(back.Nodes) != len(d.nodes) || len(back.Edges) != len(d.edges) {
		return nil, bad("board “%s” did not survive being rebuilt (%d of %d nodes).", capRunes(b.Name, 80), len(back.Nodes), len(d.nodes))
	}
	nb := &newBoard{src: b, id: ids.New(), state: state, projection: proj, dropped: d.dropped}
	for _, id := range refs.Media {
		if minted["media:"+id] {
			nb.refs = append(nb.refs, ref{"media", id})
		}
	}
	for _, id := range refs.Unfurls {
		if minted["unfurl:"+id] {
			nb.refs = append(nb.refs, ref{"unfurl", id})
		}
	}
	return nb, nil
}

func freeSlug(ctx context.Context, tx *sql.Tx, base, q string, args ...any) (string, error) {
	for i := 1; i <= 1000; i++ {
		cand := base
		if i > 1 {
			cand = fmt.Sprintf("%s-%d", base, i)
		}
		var taken bool
		if err := tx.QueryRowContext(ctx, q, append(append([]any{}, args...), cand)...).Scan(&taken); err != nil {
			return "", err
		}
		if !taken {
			return cand, nil
		}
	}
	return base + "-" + ids.New()[:6], nil
}

// projectName is the export's name, or "<name> (imported)" when the owner
// already has a project of that name.
func projectName(ctx context.Context, tx *sql.Tx, owner, raw string) (string, error) {
	base, err := boards.CleanName(raw)
	if err != nil {
		base = "Imported project"
	}
	for i := 0; i < 1000; i++ {
		cand := base
		if i > 0 {
			suffix := " (imported)"
			if i > 1 {
				suffix = fmt.Sprintf(" (imported %d)", i)
			}
			cand = capRunes(base, 80-len([]rune(suffix))) + suffix
		}
		var taken bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM projects WHERE owner_id = ? AND name = ? AND archived_at IS NULL)`, owner, cand).Scan(&taken); err != nil {
			return "", err
		}
		if !taken {
			return cand, nil
		}
	}
	return base + " " + ids.New()[:6], nil
}

func (s *Service) commitTx(ctx context.Context, tx *sql.Tx, who Importer, projectID string, m *Manifest, mediaRows []MediaMeta,
	stagedByID map[string]*media.Staged, rm *remap, unfurls []*newUnfurl, nbs []*newBoard, res *ImportResult) error {
	now := s.d.Now()
	ms := db.Millis(now)
	name, err := projectName(ctx, tx, who.ID, m.Project.Name)
	if err != nil {
		return err
	}
	slug, err := freeSlug(ctx, tx, boards.Slugify(name), `SELECT EXISTS (SELECT 1 FROM projects WHERE slug = ?)`)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO projects (id, slug, name, owner_id, created_at) VALUES (?, ?, ?, ?, ?)`, projectID, slug, name, who.ID, ms); err != nil {
		return err
	}
	res.Project = ImportedProject{ID: projectID, Name: name, Slug: slug, URL: "/#p-" + projectID}
	newIDs := map[string]string{}
	for _, nb := range nbs {
		bname, err := boards.CleanName(nb.src.Name)
		if err != nil {
			bname = "Untitled board"
		}
		bslug, err := freeSlug(ctx, tx, boards.Slugify(bname), `SELECT EXISTS (SELECT 1 FROM boards WHERE project_id = ? AND slug = ? AND deleted_at IS NULL)`, projectID)
		if err != nil {
			return err
		}
		settings := "{}"
		var probe map[string]any
		if len(nb.src.Settings) > 0 && len(nb.src.Settings) < 1<<16 && json.Unmarshal(nb.src.Settings, &probe) == nil && probe != nil {
			settings = string(nb.src.Settings)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO boards (id, project_id, name, slug, settings_json, created_by, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			nb.id, projectID, bname, bslug, settings, who.ID, ms, ms); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO board_docs (board_id, snapshot, snapshot_seq, last_seq, projection_json, snapshot_at, updated_at) VALUES (?, ?, 0, 0, ?, ?, ?)`,
			nb.id, nb.state, string(nb.projection), ms, ms); err != nil {
			return err
		}
		for _, r := range nb.refs {
			if _, err := tx.ExecContext(ctx, `INSERT INTO doc_refs (board_id, kind, ref_id) VALUES (?, ?, ?) ON CONFLICT DO NOTHING`, nb.id, r.kind, r.id); err != nil {
				return err
			}
		}
		newIDs[nb.src.ID] = nb.id
		res.Boards = append(res.Boards, ImportedBoard{ID: nb.id, Name: bname, URL: "/b/" + nb.id, Source: nb.src.ID})
	}
	for _, md := range mediaRows {
		if err := media.InsertTx(ctx, tx, rm.media[md.ID], newIDs[md.Board], stagedByID[md.ID], who.ID, now); err != nil {
			return err
		}
	}
	for _, u := range unfurls {
		if _, err := tx.ExecContext(ctx, `INSERT INTO unfurls (id, url_key, url, provider, json, status, fetched_at, expires_at, created_at, created_by, imported)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1)`, u.id, u.key, u.url, u.provider, string(u.json), u.status, u.fetchedAt, ms, ms, who.ID); err != nil {
			return fmt.Errorf("import: unfurl: %w", err)
		}
		for _, as := range u.assets {
			if _, err := tx.ExecContext(ctx, `INSERT INTO unfurl_assets (id, unfurl_id, kind, mime, size, w, h, sha256, source_url, created_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, as.ID, u.id, as.Kind, as.Mime, as.Size, as.W, as.H, as.SHA256, as.Source, ms); err != nil {
				return err
			}
		}
	}
	for _, om := range res.Members {
		if !om.Added {
			continue
		}
		var err error
		if om.Board == "" {
			_, err = tx.ExecContext(ctx, `INSERT INTO project_members (project_id, user_id, role, added_by, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)
				ON CONFLICT DO NOTHING`, projectID, om.Local.ID, om.Role, who.ID, ms, ms)
		} else {
			_, err = tx.ExecContext(ctx, `INSERT INTO board_members (board_id, user_id, role, added_by, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)
				ON CONFLICT DO NOTHING`, om.Board, om.Local.ID, om.Role, who.ID, ms, ms)
		}
		if err != nil {
			return err
		}
	}
	e := who.Actor
	e.Action, e.Target = "project.import", "project:"+projectID
	details := map[string]any{"name": name, "boards": len(nbs), "media": len(mediaRows), "unfurls": len(unfurls), "sourceHost": capRunes(m.Source.Host, 255)}
	for k, v := range e.Details {
		details[k] = v
	}
	e.Details = details
	return accounts.AuditTx(ctx, tx, e)
}

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}
