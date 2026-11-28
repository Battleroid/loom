package exportimport_test

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/exportimport"
	"github.com/Battleroid/loom/internal/synckey"
	"github.com/Battleroid/loom/internal/testutil"
)

// fakeSync stands in for the sidecar: flush is a no-op (or 502 when down),
// encode wraps the projection in a marker, project unwraps it.
type fakeSync struct {
	srv     *httptest.Server
	down    atomic.Bool
	flushes atomic.Int32
}

func newFakeSync(t *testing.T) *fakeSync {
	f := &fakeSync{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if f.down.Load() {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/flush"):
			f.flushes.Add(1)
			w.WriteHeader(http.StatusNoContent)
		case strings.HasSuffix(r.URL.Path, "/kick"):
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/internal/encode":
			var in struct{ Projection json.RawMessage }
			_ = json.NewDecoder(r.Body).Decode(&in)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": base64.StdEncoding.EncodeToString(append([]byte("FAKE"), in.Projection...))})
		case r.URL.Path == "/internal/project":
			var in struct{ State string }
			_ = json.NewDecoder(r.Body).Decode(&in)
			b, _ := base64.StdEncoding.DecodeString(in.State)
			p := json.RawMessage(bytes.TrimPrefix(b, []byte("FAKE")))
			_ = json.NewEncoder(w).Encode(map[string]any{"projection": p, "refs": refsOf(p)})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func refsOf(p []byte) map[string][]string {
	var d struct {
		Nodes map[string]struct {
			Data map[string]any `json:"data"`
		} `json:"nodes"`
	}
	_ = json.Unmarshal(p, &d)
	out := map[string][]string{"media": {}, "unfurls": {}}
	for _, n := range d.Nodes {
		if s, _ := n.Data["mediaId"].(string); s != "" {
			out["media"] = append(out["media"], s)
		}
		if s, _ := n.Data["unfurlId"].(string); s != "" {
			out["unfurls"] = append(out["unfurls"], s)
		}
	}
	sort.Strings(out["media"])
	sort.Strings(out["unfurls"])
	return out
}

type inst struct {
	t    *testing.T
	s    *testutil.Server
	sync *fakeSync
}

func fixtures(t *testing.T) string {
	d, err := filepath.Abs("../unfurl/testdata/fixtures")
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func newInst(t *testing.T, opts ...testutil.Option) *inst {
	f := newFakeSync(t)
	opts = append([]testutil.Option{testutil.Env("SYNC_INTERNAL_URL", f.srv.URL), testutil.Env("UNFURL_FIXTURES", fixtures(t))}, opts...)
	return &inst{t: t, s: testutil.NewServer(t, opts...), sync: f}
}

func (e *inst) do(c *http.Client, method, path string, body io.Reader, hdr ...string) (*http.Response, []byte) {
	e.t.Helper()
	req := e.s.Request(e.t, method, path, body)
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	res, err := c.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	return res, b
}

func (e *inst) json(c *http.Client, method, path string, in, out any) int {
	e.t.Helper()
	var rd io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		rd = bytes.NewReader(b)
	}
	res, b := e.do(c, method, path, rd, "Content-Type", "application/json", "Accept", "application/json")
	if out != nil {
		if err := json.Unmarshal(b, out); err != nil {
			e.t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, b)
		}
	}
	return res.StatusCode
}

func (e *inst) internal(method, path string, in any) int {
	e.t.Helper()
	b, _ := json.Marshal(in)
	req, _ := http.NewRequest(method, e.s.Internal.URL+path, bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+synckey.Bearer([]byte(testutil.SyncSecret)))
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	_ = res.Body.Close()
	return res.StatusCode
}

func pngBytes(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 120, 255})
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

// source is a project with a note, an image, a link with a preview and an
// edge, its snapshot written as the sidecar would.
type source struct {
	ann            *http.Client
	annID, project string
	board, board2  string
	mediaID        string
	unfurlID       string
	png            []byte
	projection     map[string]any
}

func (e *inst) seed() *source {
	t := e.t
	u, err := e.s.App.Accounts.Store().CreateUser(context.Background(), accountsNewUser("ann", "ann@example.org"), auditNone())
	if err != nil {
		t.Fatal(err)
	}
	src := &source{ann: e.s.SignIn(t, u.ID), annID: u.ID, png: pngBytes(700, 300)}
	var p struct{ ID string }
	e.json(src.ann, "POST", "/api/projects", map[string]string{"name": "Moodboard"}, &p)
	src.project = p.ID
	var b struct{ ID string }
	e.json(src.ann, "POST", "/api/projects/"+p.ID+"/boards", map[string]string{"name": "Sea"}, &b)
	src.board = b.ID
	e.json(src.ann, "POST", "/api/projects/"+p.ID+"/boards", map[string]string{"name": "Empty"}, &b)
	src.board2 = b.ID

	res, body := e.do(src.ann, "POST", "/api/boards/"+src.board+"/media", bytes.NewReader(src.png), "X-Filename", "wave.png", "Content-Type", "image/png")
	if res.StatusCode != 201 {
		t.Fatalf("upload: %d %s", res.StatusCode, body)
	}
	var m struct{ ID string }
	_ = json.Unmarshal(body, &m)
	src.mediaID = m.ID
	var un struct {
		ID    string
		Thumb string
	}
	if st := e.json(src.ann, "POST", "/api/unfurl", map[string]string{"url": "https://journal.example/field-notes", "board": src.board}, &un); st != 200 || un.Thumb == "" {
		t.Fatalf("unfurl: %d %+v", st, un)
	}
	src.unfurlID = un.ID
	src.projection = map[string]any{
		"schema": 1, "meta": map[string]any{"schema": 1, "bg": "paper"},
		"nodes": map[string]any{
			"note000001": map[string]any{"type": "note", "x": 10, "y": 20, "w": 240, "h": 180, "z": 1, "rot": 0, "locked": false, "style": map[string]any{"color": "amber"}, "by": u.ID, "at": 1700000000000, "text": "tide pools"},
			"image00001": map[string]any{"type": "image", "x": 300, "y": 20, "w": 350, "h": 150, "z": 2, "rot": 5, "locked": true, "style": map[string]any{}, "by": u.ID, "at": 1700000000001, "caption": "Low tide at 6am, **before** the fog", "data": map[string]any{"mediaId": m.ID, "name": "wave.png", "fit": "cover", "captionStyle": "below", "captionH": 52}},
			"link000001": map[string]any{"type": "link", "x": 10, "y": 400, "w": 320, "h": 240, "z": 3, "rot": 0, "locked": false, "style": map[string]any{}, "by": "someone-gone", "at": 1700000000002, "caption": "the second photo", "data": map[string]any{"url": "https://journal.example/field-notes", "unfurlId": un.ID, "show": "post", "captionStyle": "overlay-solid", "captionPos": "top"}},
		},
		"edges": map[string]any{
			"edge000001": map[string]any{"from": map[string]any{"node": "note000001", "anchor": "auto"}, "to": map[string]any{"node": "image00001", "anchor": "w"}, "style": map[string]any{"head": "arrow"}, "label": "see", "by": u.ID, "at": 1700000000003},
		},
	}
	if st := e.internal("PUT", "/internal/docs/"+src.board+"/snapshot", map[string]any{
		"coversSeq": 0, "state": base64.StdEncoding.EncodeToString([]byte("yjs-state")), "projection": src.projection,
		"refs": map[string]any{"media": []string{m.ID}, "unfurls": []string{un.ID}},
	}); st != 204 {
		t.Fatalf("snapshot: %d", st)
	}
	return src
}

func (e *inst) export(c *http.Client, project, query string) (*http.Response, []byte) {
	return e.do(c, "GET", "/api/projects/"+project+"/export"+query, nil, "Accept", "application/json")
}

func (e *inst) importZip(c *http.Client, zipb []byte, query string) (*http.Response, []byte) {
	return e.do(c, "POST", "/api/import"+query, bytes.NewReader(zipb), "Content-Type", "application/zip", "Accept", "application/json")
}

func mustExport(t *testing.T, e *inst, src *source, query string) []byte {
	t.Helper()
	res, b := e.export(src.ann, src.project, query)
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "application/zip" {
		t.Fatalf("export: %d %s", res.StatusCode, b)
	}
	return b
}

func readZip(t *testing.T, b []byte) map[string][]byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]byte{}
	for _, f := range zr.File {
		rc, _ := f.Open()
		out[f.Name], _ = io.ReadAll(rc)
		_ = rc.Close()
	}
	return out
}

func names(t *testing.T, b []byte) []string {
	zr, _ := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	var n []string
	for _, f := range zr.File {
		n = append(n, f.Name)
	}
	return n
}

func TestExportLayout(t *testing.T) {
	e := newInst(t)
	src := e.seed()
	b := mustExport(t, e, src, "")
	files := readZip(t, b)
	n := names(t, b)
	if n[len(n)-1] != "manifest.json" {
		t.Fatalf("manifest is not last: %v", n)
	}
	var m exportimport.Manifest
	if err := json.Unmarshal(files["manifest.json"], &m); err != nil {
		t.Fatal(err)
	}
	if m.Format != 1 || m.Project.Name != "Moodboard" || len(m.Boards) != 2 || m.Members != nil || m.Source.Host == "" {
		t.Fatalf("manifest: %+v", m)
	}
	if len(m.Users) != 1 || m.Users[0].Username != "ann" || m.Users[0].Email != "ann@example.org" {
		t.Fatalf("users should be the authors only: %+v", m.Users)
	}
	if len(m.Files) != len(files)-1 {
		t.Fatalf("manifest lists %d of %d files", len(m.Files), len(files)-1)
	}
	for _, f := range m.Files {
		sum := sha256.Sum256(files[f.Path])
		if hex.EncodeToString(sum[:]) != f.SHA256 || int64(len(files[f.Path])) != f.Size {
			t.Errorf("%s: sha or size wrong", f.Path)
		}
	}
	if !bytes.Equal(files["media/"+src.mediaID], src.png) {
		t.Error("media bytes differ")
	}
	if _, ok := files["boards/"+src.board2+"/doc.bin"]; ok {
		t.Error("an empty board has no state")
	}
	if string(files["boards/"+src.board+"/doc.bin"]) != "yjs-state" {
		t.Error("doc.bin is not the snapshot")
	}
	var unf []exportimport.UnfurlMeta
	_ = json.Unmarshal(files["unfurls.json"], &unf)
	if len(unf) != 1 || len(unf[0].Assets) == 0 {
		t.Fatalf("unfurls: %+v", unf)
	}
	for _, a := range unf[0].Assets {
		if _, ok := files["unfurl-assets/"+a.ID]; !ok {
			t.Errorf("asset %s missing", a.ID)
		}
	}
	if e.sync.flushes.Load() < 2 {
		t.Errorf("flushes = %d, want one per board", e.sync.flushes.Load())
	}
	// Same content, same order.
	if again := names(t, mustExport(t, e, src, "")); strings.Join(again, ",") != strings.Join(n, ",") {
		t.Errorf("order changed: %v vs %v", again, n)
	}
}

// canon replaces instance-specific ids in a projection with what they
// stand for: authors by username, media by sha, unfurls by URL.
func canon(t *testing.T, e *inst, p []byte) string {
	t.Helper()
	var d map[string]any
	if err := json.Unmarshal(p, &d); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	user := func(id string) string {
		if id == "" {
			return ""
		}
		var n string
		_ = e.s.App.DB.R.QueryRowContext(ctx, `SELECT username FROM users WHERE id = ?`, id).Scan(&n)
		return "user:" + n
	}
	for _, v := range d["nodes"].(map[string]any) {
		n := v.(map[string]any)
		n["by"] = user(n["by"].(string))
		if data, ok := n["data"].(map[string]any); ok {
			if id, ok := data["mediaId"].(string); ok {
				var sha string
				_ = e.s.App.DB.R.QueryRowContext(ctx, `SELECT sha256 FROM media WHERE id = ?`, id).Scan(&sha)
				data["mediaId"] = "sha:" + sha
			}
			if id, ok := data["unfurlId"].(string); ok {
				var u string
				_ = e.s.App.DB.R.QueryRowContext(ctx, `SELECT url FROM unfurls WHERE id = ?`, id).Scan(&u)
				data["unfurlId"] = "url:" + u
			}
		}
	}
	for _, v := range d["edges"].(map[string]any) {
		ed := v.(map[string]any)
		ed["by"] = user(ed["by"].(string))
	}
	b, _ := json.Marshal(d)
	return string(b)
}

func projectionOf(t *testing.T, e *inst, board string) []byte {
	var p string
	if err := e.s.App.DB.R.QueryRow(`SELECT projection_json FROM board_docs WHERE board_id = ?`, board).Scan(&p); err != nil {
		t.Fatal(err)
	}
	return []byte(p)
}

type importRes struct {
	Project struct{ ID, Name, Slug, URL string }
	Boards  []struct{ ID, Name, URL, Source string }
	Media   int
	Unfurls int
	Authors struct{ Matched, Unmatched int }
	Members []struct {
		Board, Username, Role string
		Local                 *struct{ ID, Username string }
		Added                 bool
	}
	Links []map[string]any
}

func TestRoundTripAcrossInstances(t *testing.T) {
	a := newInst(t)
	src := a.seed()
	zipb := mustExport(t, a, src, "")

	b := newInst(t)
	// ann imports her own export here: the manifest carries the exporter's
	// own email, so she matches herself by email (O2: never by username);
	// the node by someone-gone stays unmatched.
	u, _ := b.s.App.Accounts.Store().CreateUser(context.Background(), accountsNewUser("ann", "ann@example.org"), auditNone())
	carol := u
	cc := b.s.SignIn(t, carol.ID)
	res, body := b.importZip(cc, zipb, "")
	if res.StatusCode != 201 {
		t.Fatalf("import: %d %s", res.StatusCode, body)
	}
	var out importRes
	_ = json.Unmarshal(body, &out)
	if out.Project.Name != "Moodboard" || len(out.Boards) != 2 || out.Media != 1 || out.Unfurls != 1 || out.Authors.Matched != 1 || out.Authors.Unmatched != 1 {
		t.Fatalf("result: %s", body)
	}
	var owner string
	_ = b.s.App.DB.R.QueryRow(`SELECT owner_id FROM projects WHERE id = ?`, out.Project.ID).Scan(&owner)
	if owner != carol.ID {
		t.Fatal("the importer must own the new project")
	}
	nb := out.Boards[0].ID
	if out.Boards[0].Source != src.board || nb == src.board {
		t.Fatalf("boards: %+v", out.Boards)
	}

	got := canon(t, b, projectionOf(t, b, nb))
	want := canon(t, a, projectionOf(t, a, src.board))
	want = strings.ReplaceAll(want, `"by":"user:"`, `"by":""`) // someone-gone has no account anywhere
	if got != want {
		t.Fatalf("projection after remap:\n got %s\nwant %s", got, want)
	}
	var newMedia, newUnfurl string
	var by string
	var d struct {
		Nodes map[string]struct {
			By      string
			Caption string
			Data    map[string]any
		}
	}
	_ = json.Unmarshal(projectionOf(t, b, nb), &d)
	// Captions and their layout survive the trip.
	if img := d.Nodes["image00001"]; img.Caption != "Low tide at 6am, **before** the fog" || img.Data["captionStyle"] != "below" || img.Data["captionH"] != float64(52) {
		t.Fatalf("image caption after import: %+v", img)
	}
	if l := d.Nodes["link000001"]; l.Caption != "the second photo" || l.Data["captionStyle"] != "overlay-solid" || l.Data["captionPos"] != "top" {
		t.Fatalf("link caption after import: %+v", l)
	}
	newMedia, newUnfurl, by = d.Nodes["image00001"].Data["mediaId"].(string), d.Nodes["link000001"].Data["unfurlId"].(string), d.Nodes["note000001"].By
	if newMedia == src.mediaID || newUnfurl == src.unfurlID || by != u.ID {
		t.Fatalf("ids not remapped: media %s unfurl %s by %s", newMedia, newUnfurl, by)
	}
	if d.Nodes["link000001"].By != "" {
		t.Fatal("unmatched author must be empty")
	}

	// Media bytes identical, re-sniffed with a thumbnail.
	r, mb := b.do(cc, "GET", "/m/"+newMedia, nil)
	if r.StatusCode != 200 || !bytes.Equal(mb, src.png) {
		t.Fatalf("/m: %d, %d bytes", r.StatusCode, len(mb))
	}
	var kind, thumb string
	var w, h int
	_ = b.s.App.DB.R.QueryRow(`SELECT kind, thumb_mime, w, h FROM media WHERE id = ?`, newMedia).Scan(&kind, &thumb, &w, &h)
	if kind != "image" || thumb == "" || w != 700 || h != 300 {
		t.Fatalf("media row: %s %q %dx%d", kind, thumb, w, h)
	}
	// Refs rebuilt.
	rows, _ := b.s.App.DB.R.Query(`SELECT kind || ':' || ref_id FROM doc_refs WHERE board_id = ? ORDER BY 1`, nb)
	var refs []string
	for rows.Next() {
		var s string
		_ = rows.Scan(&s)
		refs = append(refs, s)
	}
	_ = rows.Close()
	if strings.Join(refs, ",") != "media:"+newMedia+",unfurl:"+newUnfurl {
		t.Fatalf("doc_refs: %v", refs)
	}
	// The preview and its assets were re-hosted under new ids.
	var uj struct {
		ID    string
		Thumb string
		Media []struct{ URL string }
	}
	if st := b.json(cc, "GET", "/api/unfurl/"+newUnfurl+"?board="+nb, nil, &uj); st != 200 || uj.ID != newUnfurl || uj.Thumb == "" {
		t.Fatalf("unfurl: %d %+v", st, uj)
	}
	r, ab := b.do(cc, "GET", uj.Thumb, nil)
	if r.StatusCode != 200 || len(ab) == 0 {
		t.Fatalf("asset: %d", r.StatusCode)
	}
	// The Yjs state is what the sidecar's encode returned.
	var state []byte
	var seq int
	_ = b.s.App.DB.R.QueryRow(`SELECT snapshot, snapshot_seq FROM board_docs WHERE board_id = ?`, nb).Scan(&state, &seq)
	if !bytes.HasPrefix(state, []byte("FAKE{")) || seq != 0 {
		t.Fatalf("snapshot: %q seq %d", state[:min(10, len(state))], seq)
	}

	// Importing again: a new name, and a second private preview: an imported
	// preview is never shared beyond the boards it came in with (O1).
	res, body = b.importZip(cc, zipb, "")
	var again importRes
	_ = json.Unmarshal(body, &again)
	if res.StatusCode != 201 || again.Project.Name != "Moodboard (imported)" || again.Project.Slug == out.Project.Slug {
		t.Fatalf("second import: %d %s", res.StatusCode, body)
	}
	var n int
	_ = b.s.App.DB.R.QueryRow(`SELECT count(*) FROM unfurls WHERE imported = 1`).Scan(&n)
	if n != 2 {
		t.Fatalf("unfurls = %d, want one private preview per import", n)
	}
}

func TestRoundTripSameInstance(t *testing.T) {
	e := newInst(t)
	src := e.seed()
	zipb := mustExport(t, e, src, "")
	bob := e.s.CreateUser(t, "bob", auth.RoleUser)
	bc := e.s.SignIn(t, bob.ID)
	res, body := e.importZip(bc, zipb, "")
	if res.StatusCode != 201 {
		t.Fatalf("import: %d %s", res.StatusCode, body)
	}
	var out importRes
	_ = json.Unmarshal(body, &out)
	if out.Project.Name != "Moodboard" {
		t.Fatalf("bob has no Moodboard yet: %s", out.Project.Name)
	}
	got := canon(t, e, projectionOf(t, e, out.Boards[0].ID))
	want := canon(t, e, projectionOf(t, e, src.board))
	// ann shares no project with bob, so her nodes become unattributed (O2).
	want = strings.ReplaceAll(want, `"by":"user:ann"`, `"by":""`)
	want = strings.ReplaceAll(want, `"by":"user:"`, `"by":""`)
	if got != want {
		t.Fatalf("projection:\n got %s\nwant %s", got, want)
	}
	// Bob can read the copy, and the blob is shared by sha.
	var d struct {
		Nodes map[string]struct{ Data map[string]string }
	}
	_ = json.Unmarshal(projectionOf(t, e, out.Boards[0].ID), &d)
	r, mb := e.do(bc, "GET", "/m/"+d.Nodes["image00001"].Data["mediaId"], nil)
	if r.StatusCode != 200 || !bytes.Equal(mb, src.png) {
		t.Fatalf("/m as bob: %d", r.StatusCode)
	}
	if r, _ := e.do(bc, "GET", "/m/"+src.mediaID, nil); r.StatusCode != 404 {
		t.Fatal("bob must still not see ann's original")
	}
	if d.Nodes["link000001"].Data["unfurlId"] != src.unfurlID {
		t.Fatal("same instance: the URL's preview is reused")
	}
}

func TestPermissions(t *testing.T) {
	e := newInst(t)
	src := e.seed()
	bob, err := e.s.App.Accounts.Store().CreateUser(context.Background(), accountsNewUser("bob", "bob@example.org"), auditNone())
	if err != nil {
		t.Fatal(err)
	}
	bc := e.s.SignIn(t, bob.ID)
	if r, _ := e.export(bc, src.project, ""); r.StatusCode != 404 {
		t.Fatalf("stranger: %d", r.StatusCode)
	}
	if st := e.json(src.ann, "POST", "/api/projects/"+src.project+"/members", map[string]string{"user": "bob", "role": "editor"}, nil); st != 201 {
		t.Fatalf("add member: %d", st)
	}
	// dave has no email: on import he can only match by username.
	e.s.CreateUser(t, "dave", auth.RoleUser)
	if st := e.json(src.ann, "POST", "/api/boards/"+src.board+"/members", map[string]string{"user": "dave", "role": "viewer"}, nil); st != 201 {
		t.Fatalf("add board member: %d", st)
	}
	if r, b := e.export(bc, src.project, ""); r.StatusCode != 403 {
		t.Fatalf("editor: %d %s", r.StatusCode, b)
	}
	if r, _ := e.export(e.s.Client(), src.project, ""); r.StatusCode != 401 {
		t.Fatalf("anonymous export: %d", r.StatusCode)
	}
	if r, _ := e.importZip(e.s.Client(), []byte("PK"), ""); r.StatusCode != 401 {
		t.Fatalf("anonymous import: %d", r.StatusCode)
	}
	admin := e.s.CreateUser(t, "root", auth.RoleAdmin)
	if r, _ := e.export(e.s.SignIn(t, admin.ID), src.project, ""); r.StatusCode != 200 {
		t.Fatalf("admin: %d", r.StatusCode)
	}
	if r, _ := e.export(src.ann, src.project, "?check=1"); r.StatusCode != 204 {
		t.Fatalf("check: %d", r.StatusCode)
	}

	// include=permissions lists members and links; import offers them.
	var link struct{ URL string }
	e.json(src.ann, "POST", "/api/boards/"+src.board+"/links", map[string]any{"kind": "view", "label": "for the class"}, &link)
	zipb := mustExport(t, e, src, "?include=permissions")
	var m exportimport.Manifest
	_ = json.Unmarshal(readZip(t, zipb)["manifest.json"], &m)
	if m.Members == nil || len(m.Members.Project) != 1 || m.Members.Project[0].Username != "bob" || len(m.Members.Boards) != 1 || m.Members.Boards[0].Board != src.board || len(m.Links) != 1 || m.Links[0].Label != "for the class" {
		t.Fatalf("permissions: %+v %+v", m.Members, m.Links)
	}
	if tok := link.URL[strings.LastIndex(link.URL, "/")+1:]; tok == "" || bytes.Contains(zipb, []byte(tok)) {
		t.Fatal("a link token must never be exported")
	}
	if bytes.Contains(zipb, []byte("bob@example.org")) {
		t.Fatal("an owner's export never carries members' emails (O2)")
	}
	// A site admin's export carries them; carol already shares a project
	// with bob, so he is offered (and with addMembers added); dave has no
	// email and is never matched by username alone.
	if r, b := e.export(e.s.SignIn(t, admin.ID), src.project, "?include=permissions"); r.StatusCode != 200 {
		t.Fatalf("admin export: %d", r.StatusCode)
	} else {
		zipb = b
	}
	carol := e.s.CreateUser(t, "carol", auth.RoleUser)
	cc := e.s.SignIn(t, carol.ID)
	var shared struct{ ID string }
	e.json(cc, "POST", "/api/projects", map[string]string{"name": "Carol's"}, &shared)
	if st := e.json(cc, "POST", "/api/projects/"+shared.ID+"/members", map[string]string{"user": "bob", "role": "viewer"}, nil); st != 201 {
		t.Fatalf("carol adds bob: %d", st)
	}
	_, body := e.importZip(cc, zipb, "")
	var out importRes
	_ = json.Unmarshal(body, &out)
	if len(out.Members) != 2 || out.Members[0].Local == nil || out.Members[0].Added || out.Members[1].Board != out.Boards[0].ID || len(out.Links) != 1 {
		t.Fatalf("offered: %s", body)
	}
	var n int
	_ = e.s.App.DB.R.QueryRow(`SELECT count(*) FROM project_members WHERE project_id = ?`, out.Project.ID).Scan(&n)
	if n != 0 {
		t.Fatal("members are not added without asking")
	}
	_, body = e.importZip(cc, zipb, "?addMembers=1")
	_ = json.Unmarshal(body, &out)
	_ = e.s.App.DB.R.QueryRow(`SELECT count(*) FROM project_members WHERE project_id = ? AND user_id = ? AND role = 'editor'`, out.Project.ID, bob.ID).Scan(&n)
	if n != 1 || !out.Members[0].Added || out.Members[1].Added || out.Members[1].Local != nil {
		t.Fatalf("addMembers: %d %s", n, body)
	}
	var shares int
	_ = e.s.App.DB.R.QueryRow(`SELECT count(*) FROM share_links l JOIN boards b ON b.id = l.board_id WHERE b.project_id = ?`, out.Project.ID).Scan(&shares)
	if shares != 0 {
		t.Fatal("links are never re-created")
	}
}

func TestSyncDown(t *testing.T) {
	e := newInst(t)
	src := e.seed()
	e.sync.down.Store(true)
	// Everything is in the snapshot: the export still works.
	if r, b := e.export(src.ann, src.project, ""); r.StatusCode != 200 {
		t.Fatalf("clean board, sync down: %d %s", r.StatusCode, b)
	}
	// An update newer than the snapshot can't be flushed.
	if st := e.internal("POST", "/internal/docs/"+src.board+"/updates", map[string]any{"updates": []string{base64.StdEncoding.EncodeToString([]byte("u1"))}}); st != 200 {
		t.Fatalf("append: %d", st)
	}
	r, b := e.export(src.ann, src.project, "")
	if r.StatusCode != 503 || !strings.Contains(string(b), "Sync service unavailable; export would miss recent edits.") {
		t.Fatalf("pending edits, sync down: %d %s", r.StatusCode, b)
	}
	// Up again, but the doc isn't loaded, so the flush can't cover it.
	e.sync.down.Store(false)
	if r, b := e.export(src.ann, src.project, ""); r.StatusCode != 503 || !strings.Contains(string(b), "Open the board") {
		t.Fatalf("uncompacted edits: %d %s", r.StatusCode, b)
	}
	// Import needs the sidecar to build the docs.
	if st := e.internal("PUT", "/internal/docs/"+src.board+"/snapshot", map[string]any{"coversSeq": 1, "state": base64.StdEncoding.EncodeToString([]byte("s")), "projection": src.projection, "refs": map[string]any{"media": []string{src.mediaID}, "unfurls": []string{src.unfurlID}}}); st != 204 {
		t.Fatalf("snapshot: %d", st)
	}
	zipb := mustExport(t, e, src, "")
	e.sync.down.Store(true)
	before := counts(t, e)
	r, b = e.importZip(src.ann, zipb, "")
	if r.StatusCode != 503 || !strings.Contains(string(b), "Sync service unavailable") {
		t.Fatalf("import, sync down: %d %s", r.StatusCode, b)
	}
	if after := counts(t, e); after != before {
		t.Fatalf("a failed import left something behind: %v -> %v", before, after)
	}
}

// counts is a fingerprint of what imports write: rows and files.
func counts(t *testing.T, e *inst) string {
	var parts []string
	for _, tbl := range []string{"projects", "boards", "media", "unfurls", "unfurl_assets", "doc_refs", "board_docs"} {
		var n int
		_ = e.s.App.DB.R.QueryRow(`SELECT count(*) FROM ` + tbl).Scan(&n)
		parts = append(parts, tbl+"="+itoa(n))
	}
	files := 0
	_ = filepath.Walk(e.s.App.Cfg.FilesDir, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			files++
		}
		return nil
	})
	return strings.Join(append(parts, "files="+itoa(files)), " ")
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

// rebuild copies a zip, letting mutate change or drop entries, then adds
// extra raw entries. fix recomputes manifest.json's file list.
type entry struct {
	hdr  zip.FileHeader
	data []byte
	raw  bool // data is already compressed, sizes in hdr are taken as is
}

func rebuild(t *testing.T, src []byte, fix bool, mutate func(name string, b []byte) []byte, extra ...entry) []byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(src), int64(len(src)))
	if err != nil {
		t.Fatal(err)
	}
	type kept struct {
		name string
		b    []byte
	}
	var all []kept
	var manifest []byte
	for _, f := range zr.File {
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		_ = rc.Close()
		if mutate != nil {
			b = mutate(f.Name, b)
		}
		if b == nil {
			continue
		}
		if f.Name == "manifest.json" {
			manifest = b
			continue
		}
		all = append(all, kept{f.Name, b})
	}
	if fix {
		var m map[string]any
		_ = json.Unmarshal(manifest, &m)
		var files []map[string]any
		for _, k := range all {
			s := sha256.Sum256(k.b)
			files = append(files, map[string]any{"path": k.name, "size": len(k.b), "sha256": hex.EncodeToString(s[:])})
		}
		m["files"] = files
		manifest, _ = json.Marshal(m)
	}
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	for _, k := range all {
		w, _ := zw.Create(k.name)
		_, _ = w.Write(k.b)
	}
	if manifest != nil {
		w, _ := zw.Create("manifest.json")
		_, _ = w.Write(manifest)
	}
	for _, x := range extra {
		h := x.hdr
		if x.raw {
			w, err := zw.CreateRaw(&h)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = w.Write(x.data)
			continue
		}
		w, err := zw.CreateHeader(&h)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write(x.data)
	}
	_ = zw.Close()
	return out.Bytes()
}

func deflated(b []byte) []byte {
	var out bytes.Buffer
	fw, _ := flate.NewWriter(&out, flate.BestCompression)
	_, _ = fw.Write(b)
	_ = fw.Close()
	return out.Bytes()
}

func TestMaliciousArchives(t *testing.T) {
	e := newInst(t)
	src := e.seed()
	good := mustExport(t, e, src, "")
	bob := e.s.CreateUser(t, "bob", auth.RoleUser)
	bc := e.s.SignIn(t, bob.ID)

	symlink := zip.FileHeader{Name: "media/link", Method: zip.Store}
	symlink.SetMode(os.ModeSymlink | 0o777)
	zeros := make([]byte, 64<<20)
	bomb := deflated(zeros)

	cases := []struct {
		name string
		zip  []byte
		want string
	}{
		{"not a zip", []byte("hello, this is a text file"), "This file is not a loom export."},
		{"no manifest", rebuild(t, good, false, func(n string, b []byte) []byte {
			if n == "manifest.json" {
				return nil
			}
			return b
		}), "This file is not a loom export."},
		{"newer format", rebuild(t, good, false, func(n string, b []byte) []byte {
			if n == "manifest.json" {
				return bytes.Replace(b, []byte(`"format": 1`), []byte(`"format": 2`), 1)
			}
			return b
		}), "Export format 2 is newer than this server supports."},
		{"zip slip", rebuild(t, good, false, nil, entry{hdr: zip.FileHeader{Name: "../../evil.sh", Method: zip.Store}, data: []byte("x")}), "points outside"},
		{"zip slip inside", rebuild(t, good, false, nil, entry{hdr: zip.FileHeader{Name: "media/../../x", Method: zip.Store}, data: []byte("x")}), "points outside"},
		{"absolute", rebuild(t, good, false, nil, entry{hdr: zip.FileHeader{Name: "/etc/cron.d/x", Method: zip.Store}, data: []byte("x")}), "absolute path"},
		{"drive letter", rebuild(t, good, false, nil, entry{hdr: zip.FileHeader{Name: "C:/x", Method: zip.Store}, data: []byte("x")}), "absolute path"},
		{"backslash", rebuild(t, good, false, nil, entry{hdr: zip.FileHeader{Name: `media\..\x`, Method: zip.Store}, data: []byte("x")}), "backslash"},
		{"symlink", rebuild(t, good, false, nil, entry{hdr: symlink, data: []byte("/etc/passwd")}), "is a link or a folder"},
		{"huge declared size", rebuild(t, good, false, nil, entry{raw: true, hdr: zip.FileHeader{Name: "media/huge", Method: zip.Deflate, CRC32: 0,
			CompressedSize64: uint64(len(deflated([]byte("x")))), UncompressedSize64: 1 << 42}, data: deflated([]byte("x"))}), "unpack to more than"},
		{"ratio bomb", rebuild(t, good, false, nil, entry{raw: true, hdr: zip.FileHeader{Name: "media/bomb", Method: zip.Deflate,
			CompressedSize64: uint64(len(bomb)), UncompressedSize64: uint64(len(zeros))}, data: bomb}), "zip bomb"},
		{"bad sha", rebuild(t, good, false, func(n string, b []byte) []byte {
			if strings.HasPrefix(n, "media/") {
				c := append([]byte(nil), b...)
				c[len(c)-1] ^= 0xff
				return c
			}
			return b
		}), "does not match its sha256"},
		{"bad sha in doc", rebuild(t, good, false, func(n string, b []byte) []byte {
			if strings.HasSuffix(n, "doc.json") {
				return bytes.Replace(b, []byte("tide pools"), []byte("tide_pools"), 1)
			}
			return b
		}), "does not match its sha256"},
		{"invalid node type", rebuild(t, good, true, func(n string, b []byte) []byte {
			if strings.HasSuffix(n, src.board+"/doc.json") {
				return bytes.Replace(b, []byte(`"type":"note"`), []byte(`"type":"script"`), 1)
			}
			return b
		}), "unknown type"},
		{"link without http url", rebuild(t, good, true, func(n string, b []byte) []byte {
			if strings.HasSuffix(n, src.board+"/doc.json") {
				return bytes.Replace(b, []byte(`"url":"https://journal.example/field-notes"`), []byte(`"url":"javascript:alert(1)"`), 1)
			}
			return b
		}), "link without an http(s) url"},
		{"caption that is not text", rebuild(t, good, true, func(n string, b []byte) []byte {
			if strings.HasSuffix(n, src.board+"/doc.json") {
				return bytes.Replace(b, []byte(`"caption":"the second photo"`), []byte(`"caption":{"html":"<b>x</b>"}`), 1)
			}
			return b
		}), "has a bad caption"},
		{"bad node id", rebuild(t, good, true, func(n string, b []byte) []byte {
			if strings.HasSuffix(n, src.board+"/doc.json") {
				return bytes.Replace(b, []byte(`"note000001":`), []byte(`"no<te>":`), 1)
			}
			return b
		}), "invalid node"},
		{"duplicate entry", rebuild(t, good, false, nil, entry{hdr: zip.FileHeader{Name: "media.json", Method: zip.Store}, data: []byte("[]")}), "appears twice"},
		{"duplicate by case", rebuild(t, good, false, nil, entry{hdr: zip.FileHeader{Name: "MEDIA.json", Method: zip.Store}, data: []byte("[]")}), "appears twice"},
		{"unlisted entry", rebuild(t, good, false, nil, entry{hdr: zip.FileHeader{Name: "media/extra", Method: zip.Store}, data: []byte("x")}), "not listed in manifest.json"},
		{"unknown entry", rebuild(t, good, true, nil, entry{hdr: zip.FileHeader{Name: "notes.txt", Method: zip.Store}, data: []byte("x")}), "not listed in manifest.json"},
		{"unknown entry listed", rebuild(t, rebuild(t, good, false, nil, entry{hdr: zip.FileHeader{Name: "notes.txt", Method: zip.Store}, data: []byte("x")}), true, nil), "not part of the format"},
		{"media on unknown board", rebuild(t, good, true, func(n string, b []byte) []byte {
			if n == "media.json" {
				return bytes.Replace(b, []byte(src.board), []byte("nosuchboard00000"), 1)
			}
			return b
		}), "belongs to a board"},
		{"unfurl pointing elsewhere", rebuild(t, good, true, func(n string, b []byte) []byte {
			if n == "unfurls.json" {
				return regexp.MustCompile(`"thumb":\s*"/u/[a-z0-9]+"`).ReplaceAll(b, []byte(`"thumb": "/m/`+src.mediaID+`"`))
			}
			return b
		}), "points at a file the export does not hold"},
	}
	before := counts(t, e)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, b := e.importZip(bc, c.zip, "")
			if r.StatusCode < 400 || r.StatusCode >= 500 || !strings.Contains(string(b), c.want) {
				t.Fatalf("got %d %s, want 4xx with %q", r.StatusCode, b, c.want)
			}
			if after := counts(t, e); after != before {
				t.Fatalf("a refused import left something behind: %s -> %s", before, after)
			}
		})
	}
	// The untouched archive still imports, and a rebuilt-but-equal one too.
	if r, b := e.importZip(bc, rebuild(t, good, true, nil), ""); r.StatusCode != 201 {
		t.Fatalf("rebuilt good archive: %d %s", r.StatusCode, b)
	}
}

func TestImportLimitsAndForms(t *testing.T) {
	e := newInst(t, testutil.Env("MAX_IMPORT", "8KiB"))
	src := e.seed()
	good := mustExport(t, e, src, "")
	if len(good) <= 8<<10 {
		t.Skip("export smaller than the cap")
	}
	r, b := e.importZip(src.ann, good, "")
	if r.StatusCode != 413 || !strings.Contains(string(b), "8 KiB") {
		t.Fatalf("over the cap: %d %s", r.StatusCode, b)
	}
}

func TestImportMultipart(t *testing.T) {
	e := newInst(t)
	src := e.seed()
	good := mustExport(t, e, src, "")
	var body bytes.Buffer
	mw := newMultipart(&body)
	_ = mw.WriteField("note", "ignored")
	fw, _ := mw.CreateFormFile("file", "export.zip")
	_, _ = fw.Write(good)
	_ = mw.Close()
	r, b := e.do(src.ann, "POST", "/api/import", &body, "Content-Type", mw.FormDataContentType(), "Accept", "application/json")
	var out importRes
	_ = json.Unmarshal(b, &out)
	if r.StatusCode != 201 || out.Project.Name != "Moodboard (imported)" {
		t.Fatalf("multipart: %d %s", r.StatusCode, b)
	}
}

func accountsNewUser(name, email string) accounts.NewUser {
	return accounts.NewUser{Username: name, Email: email, Role: auth.RoleUser}
}

func auditNone() accounts.AuditEntry { return accounts.AuditEntry{} }

func newMultipart(w io.Writer) *multipart.Writer { return multipart.NewWriter(w) }

// Whatever this server exports, it imports: a dangling edge (toJSON keeps
// it), an upload placeholder (mediaId "") and a long, repetitive note whose
// doc.json would deflate past the zip-bomb ratio.
func TestOwnExportsAlwaysImport(t *testing.T) {
	e := newInst(t)
	src := e.seed()
	p := src.projection
	nodes := p["nodes"].(map[string]any)
	nodes["upload0001"] = map[string]any{"type": "image", "x": 0, "y": 0, "w": 100, "h": 100, "z": 4, "rot": 0, "locked": false, "style": map[string]any{}, "by": src.annID, "at": 1, "data": map[string]any{"mediaId": "", "name": "half.png"}}
	nodes["longnote01"] = map[string]any{"type": "note", "x": 0, "y": 0, "w": 100, "h": 100, "z": 5, "rot": 0, "locked": false, "style": map[string]any{}, "by": src.annID, "at": 1, "text": strings.Repeat("a", 3<<20)}
	p["edges"].(map[string]any)["dangling01"] = map[string]any{"from": map[string]any{"node": "note000001", "anchor": "auto"}, "to": map[string]any{"node": "deletednode", "anchor": "auto"}, "style": map[string]any{}, "label": "", "by": "", "at": 1}
	if st := e.internal("PUT", "/internal/docs/"+src.board+"/snapshot", map[string]any{"coversSeq": 0, "state": base64.StdEncoding.EncodeToString([]byte("s")), "projection": p,
		"refs": map[string]any{"media": []string{src.mediaID}, "unfurls": []string{src.unfurlID}}}); st != 204 {
		t.Fatalf("snapshot: %d", st)
	}
	zipb := mustExport(t, e, src, "")
	res, body := e.importZip(src.ann, zipb, "")
	if res.StatusCode != 201 {
		t.Fatalf("import of our own export: %d %s", res.StatusCode, body)
	}
	var out struct {
		DroppedEdges int
		Boards       []struct{ ID string }
	}
	_ = json.Unmarshal(body, &out)
	var d struct {
		Nodes map[string]struct{ Data map[string]any }
		Edges map[string]any
	}
	_ = json.Unmarshal(projectionOf(t, e, out.Boards[0].ID), &d)
	if out.DroppedEdges != 1 || len(d.Nodes) != 5 || len(d.Edges) != 1 || d.Nodes["upload0001"].Data["mediaId"] != "" {
		t.Fatalf("dropped %d, %d nodes, %d edges, placeholder %v", out.DroppedEdges, len(d.Nodes), len(d.Edges), d.Nodes["upload0001"].Data)
	}
}
