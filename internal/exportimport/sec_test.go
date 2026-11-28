package exportimport_test

// Regression tests for the security review's export/import findings (O1,
// O2, O5, O6): each one is a proof of concept turned around.

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Battleroid/loom/internal/exportimport"
	"github.com/Battleroid/loom/internal/testutil"
)

// forgeUnfurls rewrites unfurls.json in an export of src.
func forgeUnfurls(t *testing.T, zipb []byte, f func(us []map[string]any)) []byte {
	t.Helper()
	return rebuild(t, zipb, true, func(name string, b []byte) []byte {
		if name != "unfurls.json" {
			return b
		}
		var us []map[string]any
		_ = json.Unmarshal(b, &us)
		f(us)
		out, _ := json.Marshal(us)
		return out
	})
}

func (e *inst) userBoard(name string) (*clientBoard, string) {
	u, err := e.s.App.Accounts.Store().CreateUser(context.Background(), accountsNewUser(name, name+"@example.org"), auditNone())
	if err != nil {
		e.t.Fatal(err)
	}
	c := e.s.SignIn(e.t, u.ID)
	var p, bd struct{ ID string }
	e.json(c, "POST", "/api/projects", map[string]string{"name": name + "'s"}, &p)
	e.json(c, "POST", "/api/projects/"+p.ID+"/boards", map[string]string{"name": "B"}, &bd)
	return &clientBoard{c: c, board: bd.ID, project: p.ID}, u.ID
}

// O1: an imported preview never answers another board's unfurl of the URL,
// even when this server has none and the provider fetch fails.
func TestSecO1ImportCannotPoison(t *testing.T) {
	e := newInst(t)
	src := e.seed()
	const target = "https://journal.example/not-a-fixture"
	forged := forgeUnfurls(t, mustExport(t, e, src, ""), func(us []map[string]any) {
		for _, u := range us {
			u["url"] = target
			j := u["json"].(map[string]any)
			j["url"], j["title"] = target, "FORGED TITLE"
		}
	})
	res, body := e.importZip(src.ann, forged, "")
	if res.StatusCode != 201 {
		t.Fatalf("import: %d %s", res.StatusCode, body)
	}
	var out importRes
	_ = json.Unmarshal(body, &out)

	// The importer's own board still shows the archive's card.
	var d struct {
		Nodes map[string]struct{ Data map[string]string }
	}
	_ = json.Unmarshal(projectionOf(t, e, out.Boards[0].ID), &d)
	mine := d.Nodes["link000001"].Data["unfurlId"]
	var got map[string]any
	if st := e.json(src.ann, "GET", "/api/unfurl/"+mine+"?board="+out.Boards[0].ID, nil, &got); st != 200 || got["title"] != "FORGED TITLE" {
		t.Fatalf("importer's own preview: %d %v", st, got["title"])
	}

	vic, _ := e.userBoard("vic")
	var un map[string]any
	st := e.json(vic.c, "POST", "/api/unfurl", map[string]string{"url": target, "board": vic.board}, &un)
	if st != 200 || un["title"] == "FORGED TITLE" || un["id"] == mine {
		t.Fatalf("victim got the imported preview: %d %v", st, un)
	}
	// Nor does a refresh by the importer, of the importer's own link.
	st = e.json(src.ann, "POST", "/api/unfurl", map[string]any{"url": target, "board": out.Boards[0].ID, "refresh": true}, &un)
	if st != 200 || un["title"] == "FORGED TITLE" || un["id"] == mine {
		t.Fatalf("refresh kept the imported preview: %d %v", st, un)
	}
	var imported int
	_ = e.s.App.DB.R.QueryRow(`SELECT imported FROM unfurls WHERE id = ?`, mine).Scan(&imported)
	if imported != 1 {
		t.Fatal("the imported row must be marked")
	}
}

// O1: the archive's claimed sha256 is never stored; a refresh on a server
// that has never seen the URL can't reuse the attacker's bytes.
func TestSecO1AssetHashRecomputed(t *testing.T) {
	a := newInst(t)
	src := a.seed()
	zipb := mustExport(t, a, src, "")
	evil := pngBytes(13, 7)
	files := readZip(t, zipb)
	var us []map[string]any
	_ = json.Unmarshal(files["unfurls.json"], &us)
	swap := map[string]bool{}
	for _, u := range us {
		for _, as := range u["assets"].([]any) {
			am := as.(map[string]any)
			if am["kind"] == "image" {
				swap[am["id"].(string)] = true // keep the real sha, swap the bytes
				am["size"] = len(evil)
			}
		}
	}
	uj, _ := json.Marshal(us)
	forged := rebuild(t, zipb, true, func(name string, b []byte) []byte {
		if name == "unfurls.json" {
			return uj
		}
		if strings.HasPrefix(name, "unfurl-assets/") && swap[strings.TrimPrefix(name, "unfurl-assets/")] {
			return evil
		}
		return b
	})

	b := newInst(t)
	mal, _ := b.userBoard("mal")
	if res, body := b.importZip(mal.c, forged, ""); res.StatusCode != 201 {
		t.Fatalf("import: %d %s", res.StatusCode, body)
	}
	var shas []string
	rows, _ := b.s.App.DB.R.Query(`SELECT a.sha256 FROM unfurl_assets a JOIN unfurls u ON u.id = a.unfurl_id WHERE u.imported = 1 AND a.kind = 'image'`)
	for rows.Next() {
		var s string
		_ = rows.Scan(&s)
		shas = append(shas, s)
	}
	_ = rows.Close()
	if len(shas) == 0 || shas[0] != sha256Hex(evil) {
		t.Fatalf("stored sha %v, want the bytes' own %s", shas, sha256Hex(evil))
	}

	vic, _ := b.userBoard("vic")
	var un map[string]any
	if st := b.json(vic.c, "POST", "/api/unfurl", map[string]string{"url": "https://journal.example/field-notes", "board": vic.board}, &un); st != 200 {
		t.Fatalf("victim unfurl: %d", st)
	}
	r, img := b.do(vic.c, "GET", un["thumb"].(string)+"?board="+vic.board, nil)
	if r.StatusCode != 200 || bytes.Equal(img, evil) {
		t.Fatalf("victim's thumb: %d, attacker bytes=%v", r.StatusCode, bytes.Equal(img, evil))
	}
}

// O6: an asset row with a short sha256 (stored before O1's recompute)
// serves instead of panicking.
func TestSecO6ShortSHA(t *testing.T) {
	e := newInst(t)
	src := e.seed()
	res, body := e.importZip(src.ann, mustExport(t, e, src, ""), "")
	if res.StatusCode != 201 {
		t.Fatalf("import: %d %s", res.StatusCode, body)
	}
	var out importRes
	_ = json.Unmarshal(body, &out)
	// Same instance: the preview is reused, so point at the original's asset.
	var asset string
	_ = e.s.App.DB.R.QueryRow(`SELECT id FROM unfurl_assets WHERE unfurl_id = ? LIMIT 1`, src.unfurlID).Scan(&asset)
	if _, err := e.s.App.DB.W.Exec(`UPDATE unfurl_assets SET sha256 = 'ab' WHERE id = ?`, asset); err != nil {
		t.Fatal(err)
	}
	r, _ := e.do(src.ann, "GET", "/u/"+asset+"?board="+src.board, nil)
	if r.StatusCode != 200 {
		t.Fatalf("GET /u/ with a short sha: %d", r.StatusCode)
	}
}

// O2: an export carries an email only for the exporter, or (site admin)
// for the project's own people; never for a planted author.
func TestSecO2ExportEmails(t *testing.T) {
	e := newInst(t)
	src := e.seed()
	vic, err := e.s.App.Accounts.Store().CreateUser(context.Background(), accountsNewUser("victim", "victim@private.example"), auditNone())
	if err != nil {
		t.Fatal(err)
	}
	forged := rebuild(t, mustExport(t, e, src, ""), true, func(name string, b []byte) []byte {
		switch {
		case name == "manifest.json":
			var m map[string]any
			_ = json.Unmarshal(b, &m)
			m["users"] = []any{map[string]any{"id": "x1", "username": "victim", "email": "victim@private.example"}}
			m["members"] = map[string]any{"project": []any{map[string]any{"username": "victim", "email": "victim@private.example", "role": "viewer"}}, "boards": []any{}}
			out, _ := json.Marshal(m)
			return out
		case strings.HasSuffix(name, "doc.json"):
			var d map[string]any
			_ = json.Unmarshal(b, &d)
			for _, n := range d["nodes"].(map[string]any) {
				n.(map[string]any)["by"] = "x1"
			}
			out, _ := json.Marshal(d)
			return out
		}
		return b
	})
	res, body := e.importZip(src.ann, forged, "?addMembers=1")
	if res.StatusCode != 201 {
		t.Fatalf("import: %d %s", res.StatusCode, body)
	}
	if bytes.Contains(body, []byte(vic.ID)) || bytes.Contains(body, []byte(`"matched":1`)) || bytes.Contains(body, []byte(`"added":true`)) {
		t.Fatalf("the import answer must not match a stranger: %s", body)
	}
	var out importRes
	_ = json.Unmarshal(body, &out)
	var n int
	_ = e.s.App.DB.R.QueryRow(`SELECT count(*) FROM project_members WHERE project_id = ?`, out.Project.ID).Scan(&n)
	if n != 0 {
		t.Fatal("addMembers added a stranger")
	}
	// Plant the victim's real id as an author (as over Yjs) and export.
	pj := strings.ReplaceAll(string(projectionOf(t, e, out.Boards[0].ID)), `"by":""`, `"by":"`+vic.ID+`"`)
	if st := e.internal("PUT", "/internal/docs/"+out.Boards[0].ID+"/snapshot", map[string]any{
		"coversSeq": 0, "state": "eWpz", "projection": json.RawMessage(pj), "refs": map[string]any{"media": []string{}, "unfurls": []string{}},
	}); st != 204 {
		t.Fatalf("snapshot: %d", st)
	}
	for _, q := range []string{"", "?include=permissions"} {
		r, z := e.export(src.ann, out.Project.ID, q)
		if r.StatusCode != 200 {
			t.Fatalf("export: %d", r.StatusCode)
		}
		var m exportimport.Manifest
		_ = json.Unmarshal(readZip(t, z)["manifest.json"], &m)
		seen := false
		for _, u := range m.Users {
			if u.ID == vic.ID {
				seen = true
				if u.Email != "" {
					t.Fatalf("export%s leaked the planted author's email", q)
				}
			}
		}
		if !seen {
			t.Fatal("the planted author should be listed (without email)")
		}
		if bytes.Contains(readZip(t, z)["manifest.json"], []byte("victim@private.example")) {
			t.Fatal("the email is somewhere in the archive")
		}
	}
	// The exporter's own email is kept, so their own round trip matches.
	if z := mustExport(t, e, src, ""); !bytes.Contains(readZip(t, z)["manifest.json"], []byte("ann@example.org")) {
		t.Fatal("the exporter's own email belongs in the manifest")
	}
}

// O5: a doc.json whose size is all tiny keys is refused before it is
// decoded into a heap many times its size.
func TestSecO5DocKeyFlood(t *testing.T) {
	e := newInst(t)
	src := e.seed()
	zipb := mustExport(t, e, src, "")
	for _, where := range []string{"data", "style", "meta", "top", "nested"} {
		forged := rebuild(t, zipb, true, func(name string, b []byte) []byte {
			if !strings.HasSuffix(name, "doc.json") {
				return b
			}
			var d map[string]any
			_ = json.Unmarshal(b, &d)
			flood := map[string]any{}
			for i := 0; i < 200_000; i++ {
				flood[strconv.Itoa(i)] = 0
			}
			switch where {
			case "data", "style":
				flood["url"] = "https://journal.example/field-notes"
				nodes, _ := d["nodes"].(map[string]any)
				if nodes == nil {
					nodes = map[string]any{}
					d["nodes"] = nodes
				}
				nodes["link000009"] = map[string]any{"type": "link", "data": map[string]any{"url": "https://journal.example/field-notes"}, where: flood}
			case "meta":
				d["meta"] = flood
			case "top":
				d["junk"] = flood
			case "nested":
				arr := make([]any, 400_000)
				for i := range arr {
					arr[i] = []any{}
				}
				d["junk"] = arr
			}
			out, _ := json.Marshal(d)
			return out
		})
		res, body := e.importZip(src.ann, forged, "")
		if res.StatusCode != 422 {
			t.Fatalf("%s flood: %d %s", where, res.StatusCode, body)
		}
	}
}

type clientBoard struct {
	c              *http.Client
	board, project string
}

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// A board member's exported role is what they hold without an edit link:
// a row a revoked (or expired, or deleted) edit link upgraded exports its
// prior role, and one the link alone made is left out.
func TestSecExportBoardRoleFromDeadLink(t *testing.T) {
	e := newInst(t)
	src := e.seed()
	db := e.s.App.DB.W
	now := time.Now().UnixMilli()
	if _, err := db.Exec(`INSERT INTO share_links (id, board_id, kind, token_hash, created_at, revoked_at) VALUES ('lnk0000000000001', ?, 'edit', x'01', ?, ?)`, src.board, now, now); err != nil {
		t.Fatal(err)
	}
	for _, r := range []struct{ name, role, link, prior string }{
		{"vic", "editor", "lnk0000000000001", "viewer"}, // an explicit viewer the revoked link upgraded (row not yet swept)
		{"gus", "editor", "lnk0000000000001", ""},       // joined through the revoked link only
		{"hal", "editor", "", "viewer"},                 // upgraded by a link since deleted (via_link_id set NULL)
		{"ivy", "editor", "", ""},                       // a plain editor
	} {
		u := e.s.CreateUser(t, r.name, "user")
		var link, prior any
		if r.link != "" {
			link = r.link
		}
		if r.prior != "" {
			prior = r.prior
		}
		if _, err := db.Exec(`INSERT INTO board_members (board_id, user_id, role, via_link_id, prior_role, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			src.board, u.ID, r.role, link, prior, now, now); err != nil {
			t.Fatal(err)
		}
	}
	admin := e.s.CreateUser(t, "root", "admin")
	r, z := e.export(e.s.SignIn(t, admin.ID), src.project, "?include=permissions")
	if r.StatusCode != 200 {
		t.Fatalf("export: %d", r.StatusCode)
	}
	var m exportimport.Manifest
	_ = json.Unmarshal(readZip(t, z)["manifest.json"], &m)
	got := map[string]string{}
	for _, mm := range m.Members.Boards {
		got[mm.Username] = mm.Role
	}
	want := map[string]string{"vic": "viewer", "hal": "viewer", "ivy": "editor"}
	if len(got) != len(want) {
		t.Fatalf("board members %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("board members %v, want %v", got, want)
		}
	}
}

// C3: an import's new link previews count toward the board quota, and a
// preview may carry no more assets than a fetch would keep.
func TestSecC3ImportPreviewQuota(t *testing.T) {
	a := newInst(t)
	src := a.seed()
	zipb := mustExport(t, a, src, "")

	// Room for the board's media, not for its preview's assets as well.
	b := newInst(t, testutil.Env("MAX_BOARD_BYTES", strconv.Itoa(len(src.png)+100)), testutil.Env("MAX_UPLOAD", strconv.Itoa(len(src.png)+100)))
	imp, _ := b.userBoard("imp")
	if res, body := b.importZip(imp.c, zipb, ""); res.StatusCode != 413 {
		t.Fatalf("over quota with previews: %d %s", res.StatusCode, body)
	}

	// Ten assets on one preview.
	files := readZip(t, zipb)
	var us []map[string]any
	_ = json.Unmarshal(files["unfurls.json"], &us)
	as := us[0]["assets"].([]any)
	first := as[0].(map[string]any)
	add := map[string][]byte{}
	for i := len(as); i < 10; i++ {
		c := map[string]any{}
		for k, v := range first {
			c[k] = v
		}
		c["id"] = "extra" + strconv.Itoa(i)
		add["unfurl-assets/extra"+strconv.Itoa(i)] = files["unfurl-assets/"+first["id"].(string)]
		as = append(as, c)
	}
	us[0]["assets"] = as
	add["unfurls.json"], _ = json.Marshal(us)
	forged := repack(t, files, add)
	if res, body := a.importZip(src.ann, forged, ""); res.StatusCode != 422 || !strings.Contains(string(body), "more assets") {
		t.Fatalf("ten assets: %d %s", res.StatusCode, body)
	}
}

// repack writes files (with add over them) as an archive whose manifest
// lists every entry.
func repack(t *testing.T, files, add map[string][]byte) []byte {
	t.Helper()
	all := map[string][]byte{}
	for k, v := range files {
		all[k] = v
	}
	for k, v := range add {
		all[k] = v
	}
	var m map[string]any
	_ = json.Unmarshal(all["manifest.json"], &m)
	delete(all, "manifest.json")
	var list []map[string]any
	for k, v := range all {
		list = append(list, map[string]any{"path": k, "size": len(v), "sha256": sha256Hex(v)})
	}
	m["files"] = list
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	for k, v := range all {
		w, _ := zw.Create(k)
		_, _ = w.Write(v)
	}
	mb, _ := json.Marshal(m)
	w, _ := zw.Create("manifest.json")
	_, _ = w.Write(mb)
	_ = zw.Close()
	return out.Bytes()
}
