package syncapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Battleroid/loom/internal/db"
	"github.com/Battleroid/loom/internal/synckey"
)

var bearer = synckey.Bearer([]byte(strings.Repeat("s", 32)))

type fixture struct {
	t   *testing.T
	db  *db.DB
	api *API
	srv *httptest.Server
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "loom.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if _, err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	_, err = d.W.ExecContext(ctx, `
		INSERT INTO users (id, username, created_at, updated_at) VALUES ('uuuuvvvvwwwwxxxx', 'ann', 0, 0);
		INSERT INTO projects (id, slug, name, owner_id, created_at) VALUES ('pppppppppppppppp', 'p', 'P', 'uuuuvvvvwwwwxxxx', 0);
		INSERT INTO boards (id, project_id, name, slug, created_at, updated_at) VALUES ('aaaabbbbccccdddd', 'pppppppppppppppp', 'B', 'b', 0, 0);
		INSERT INTO board_docs (board_id, updated_at) VALUES ('aaaabbbbccccdddd', 0);
		INSERT INTO boards (id, project_id, name, slug, created_at, updated_at, deleted_at) VALUES ('deaddeaddeaddead', 'pppppppppppppppp', 'Gone', 'gone', 0, 0, 1);`)
	if err != nil {
		t.Fatal(err)
	}
	api := New(Deps{DB: d, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Bearer: bearer})
	srv := httptest.NewServer(api.Handler())
	t.Cleanup(srv.Close)
	return &fixture{t: t, db: d, api: api, srv: srv}
}

const board = "aaaabbbbccccdddd"

func (f *fixture) call(method, path string, body any) (int, []byte) {
	f.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, f.srv.URL+path, rd)
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("Content-Type", "application/json")
	res, err := f.srv.Client().Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	out, _ := io.ReadAll(res.Body)
	return res.StatusCode, out
}

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func (f *fixture) post(updates ...string) []int64 {
	f.t.Helper()
	enc := make([]string, len(updates))
	for i, u := range updates {
		enc[i] = b64(u)
	}
	code, body := f.call("POST", "/internal/docs/"+board+"/updates", map[string]any{"updates": enc})
	if code != 200 {
		f.t.Fatalf("updates: %d %s", code, body)
	}
	var out struct{ Seqs []int64 }
	if err := json.Unmarshal(body, &out); err != nil {
		f.t.Fatal(err)
	}
	return out.Seqs
}

func (f *fixture) snap(covers int64, state string, refs Refs) int {
	f.t.Helper()
	code, _ := f.call("PUT", "/internal/docs/"+board+"/snapshot", map[string]any{
		"coversSeq": covers, "state": b64(state), "projection": map[string]any{"schema": 1, "meta": map[string]any{}, "nodes": map[string]any{}, "edges": map[string]any{}},
		"refs": refs,
	})
	return code
}

type loaded struct {
	Snapshot    *string `json:"snapshot"`
	SnapshotSeq int64   `json:"snapshotSeq"`
	Updates     []struct {
		Seq  int64  `json:"seq"`
		Data string `json:"data"`
	} `json:"updates"`
}

func (f *fixture) load() loaded {
	f.t.Helper()
	code, body := f.call("GET", "/internal/docs/"+board, nil)
	if code != 200 {
		f.t.Fatalf("load: %d %s", code, body)
	}
	var l loaded
	if err := json.Unmarshal(body, &l); err != nil {
		f.t.Fatal(err)
	}
	return l
}

func TestRoundTrip(t *testing.T) {
	f := newFixture(t)
	l := f.load()
	if l.Snapshot != nil || l.SnapshotSeq != 0 || len(l.Updates) != 0 {
		t.Fatalf("empty doc: %+v", l)
	}
	if got := f.post("u1", "u2", "u3"); fmt.Sprint(got) != "[1 2 3]" {
		t.Fatalf("seqs %v", got)
	}
	l = f.load()
	if len(l.Updates) != 3 || l.Updates[2].Seq != 3 || l.Updates[2].Data != b64("u3") {
		t.Fatalf("updates %+v", l.Updates)
	}
	if code := f.snap(3, "state@3", Refs{Media: []string{"m1", "m2"}, Unfurls: []string{"x1"}}); code != 204 {
		t.Fatalf("snapshot: %d", code)
	}
	// Seqs keep counting after the snapshot pruned rows 1-3.
	if got := f.post("u4"); fmt.Sprint(got) != "[4]" {
		t.Fatalf("seq after snapshot %v", got)
	}
	l = f.load()
	if l.Snapshot == nil || *l.Snapshot != b64("state@3") || l.SnapshotSeq != 3 || len(l.Updates) != 1 || l.Updates[0].Seq != 4 {
		t.Fatalf("after snapshot %+v", l)
	}
	var n int
	_ = f.db.R.QueryRow(`SELECT count(*) FROM board_doc_updates WHERE board_id = ?`, board).Scan(&n)
	if n != 1 {
		t.Errorf("%d update rows kept", n)
	}
	refs := func() string {
		rows, _ := f.db.R.Query(`SELECT kind || ':' || ref_id FROM doc_refs WHERE board_id = ? ORDER BY 1`, board)
		defer func() { _ = rows.Close() }()
		var out []string
		for rows.Next() {
			var s string
			_ = rows.Scan(&s)
			out = append(out, s)
		}
		return strings.Join(out, ",")
	}
	if got := refs(); got != "media:m1,media:m2,unfurl:x1" {
		t.Errorf("refs %q", got)
	}
	// A stale snapshot is refused and changes nothing; an equal one replaces.
	if code := f.snap(2, "old", Refs{}); code != http.StatusConflict {
		t.Errorf("stale snapshot: %d", code)
	}
	if code := f.snap(3, "again@3", Refs{Media: []string{"m3"}}); code != 204 {
		t.Errorf("equal snapshot: %d", code)
	}
	if l := f.load(); *l.Snapshot != b64("again@3") {
		t.Errorf("equal snapshot not stored")
	}
	if got := refs(); got != "media:m3" {
		t.Errorf("refs not replaced: %q", got)
	}
	var proj string
	_ = f.db.R.QueryRow(`SELECT projection_json FROM board_docs WHERE board_id = ?`, board).Scan(&proj)
	if !strings.Contains(proj, `"schema":1`) {
		t.Errorf("projection %q", proj)
	}
}

// A snapshot that claims more than was stored moves the counter past it,
// so the next update is not hidden behind snapshot_seq.
func TestSnapshotAheadOfUpdates(t *testing.T) {
	f := newFixture(t)
	f.post("u1")
	if code := f.snap(5, "s", Refs{}); code != 204 {
		t.Fatal(code)
	}
	if got := f.post("u"); fmt.Sprint(got) != "[6]" {
		t.Fatalf("seq %v", got)
	}
	if l := f.load(); len(l.Updates) != 1 || l.Updates[0].Seq != 6 {
		t.Fatalf("%+v", l)
	}
}

func TestAuthAndErrors(t *testing.T) {
	f := newFixture(t)
	for _, auth := range []string{"", "Bearer nope", "Basic " + bearer, "Bearer " + bearer + "x"} {
		req, _ := http.NewRequest("GET", f.srv.URL+"/internal/docs/"+board, nil)
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		// A cookie is never a credential here.
		req.AddCookie(&http.Cookie{Name: "__Host-loom_session", Value: "x"})
		res, err := f.srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != http.StatusUnauthorized {
			t.Errorf("auth %q: %d", auth, res.StatusCode)
		}
	}
	if code, _ := f.call("GET", "/internal/healthz", nil); code != 200 {
		t.Errorf("healthz %d", code)
	}
	for _, id := range []string{"deaddeaddeaddead", "nosuchboardxxxxx"} {
		if code, _ := f.call("GET", "/internal/docs/"+id, nil); code != 404 {
			t.Errorf("load %s: %d", id, code)
		}
		if code, _ := f.call("POST", "/internal/docs/"+id+"/updates", map[string]any{"updates": []string{b64("x")}}); code != 404 {
			t.Errorf("updates %s: %d", id, code)
		}
		if code, _ := f.call("PUT", "/internal/docs/"+id+"/snapshot", map[string]any{"coversSeq": 0, "state": b64("x"), "projection": map[string]any{}}); code != 404 {
			t.Errorf("snapshot %s: %d", id, code)
		}
	}
	bad := []map[string]any{
		{"state": b64("x"), "projection": map[string]any{}},                  // no coversSeq
		{"coversSeq": 1, "state": "", "projection": map[string]any{}},        // no state
		{"coversSeq": 1, "state": "!!", "projection": map[string]any{}},      // not base64
		{"coversSeq": 1, "state": b64("x"), "projection": []int{1}},          // not an object
		{"coversSeq": -1, "state": b64("x"), "projection": map[string]any{}}, // negative
	}
	for i, b := range bad {
		if code, _ := f.call("PUT", "/internal/docs/"+board+"/snapshot", b); code != 400 {
			t.Errorf("bad snapshot %d: %d", i, code)
		}
	}
	if code, _ := f.call("POST", "/internal/docs/"+board+"/updates", map[string]any{"updates": []string{"%%"}}); code != 400 {
		t.Errorf("bad update: %d", code)
	}
}

// Fencing with concurrent writers: compactions with distinct coversSeq race
// each other and a stream of new updates. The stored snapshot ends as the
// highest one, each refused PUT really was older than one already stored,
// and no update above the final snapshot is lost.
func TestFencingConcurrentWriters(t *testing.T) {
	f := newFixture(t)
	const pre = 40
	ups := make([]string, pre)
	for i := range ups {
		ups[i] = fmt.Sprintf("u%d", i+1)
	}
	f.post(ups...)

	covers := rand.Perm(pre)
	var (
		wg     sync.WaitGroup
		mu     sync.Mutex
		posted []int64
	)
	for _, c := range covers {
		wg.Add(1)
		go func(c int64) {
			defer wg.Done()
			code := f.snap(c, fmt.Sprintf("state@%d", c), Refs{Media: []string{fmt.Sprintf("m%d", c)}})
			switch code {
			case 204:
			case 409:
			default:
				t.Errorf("snapshot %d: %d", c, code)
			}
		}(int64(c + 1))
	}
	for i := range 10 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			s := f.post(fmt.Sprintf("late%d", i))
			mu.Lock()
			posted = append(posted, s...)
			mu.Unlock()
		}(i)
	}
	wg.Wait()

	l := f.load()
	if l.SnapshotSeq != pre || *l.Snapshot != b64(fmt.Sprintf("state@%d", pre)) {
		t.Fatalf("final snapshot %d %q, want %d", l.SnapshotSeq, *l.Snapshot, pre)
	}
	// Every late update has a seq above the old ones and is still loadable.
	have := map[int64]bool{}
	for _, u := range l.Updates {
		have[u.Seq] = true
		if u.Seq <= pre {
			t.Errorf("update %d at or below the snapshot was kept", u.Seq)
		}
	}
	for _, s := range posted {
		if s <= pre || !have[s] {
			t.Errorf("late update %d lost (have %v)", s, have)
		}
	}
	var refs string
	_ = f.db.R.QueryRow(`SELECT group_concat(ref_id) FROM doc_refs WHERE board_id = ?`, board).Scan(&refs)
	if refs != fmt.Sprintf("m%d", pre) {
		t.Errorf("refs %q", refs)
	}
	// And the refusals were genuine: a stale write after the fact still fails.
	if code := f.snap(pre-1, "late", Refs{}); code != 409 {
		t.Errorf("stale after race: %d", code)
	}
}

func TestBodyLimit(t *testing.T) {
	f := newFixture(t)
	big := `{"updates":["` + strings.Repeat("A", MaxUpdatesBody) + `"]}`
	req, _ := http.NewRequest("POST", f.srv.URL+"/internal/docs/"+board+"/updates", strings.NewReader(big))
	req.Header.Set("Authorization", "Bearer "+bearer)
	res, err := f.srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized: %d", res.StatusCode)
	}
}

// TestSecP2TolerantRefs: one non-string ref (an editor can put anything in
// a node's data) must not make every snapshot of the board fail. Refs that
// are not strings are skipped; the rest are stored.
func TestSecP2TolerantRefs(t *testing.T) {
	f := newFixture(t)
	f.post("u1")
	for i, raw := range []string{
		`{"media":[{"evil":1},"m1",7,null,"",["x"],"m2"],"unfurls":[true,"x1"]}`,
		`{"media":"m1","unfurls":{"a":1}}`,
		`[1,2]`,
		`"refs"`,
		`null`,
	} {
		body := map[string]any{
			"coversSeq":  1,
			"state":      b64("state"),
			"projection": map[string]any{"schema": 1},
			"refs":       json.RawMessage(raw),
		}
		code, out := f.call("PUT", "/internal/docs/"+board+"/snapshot", body)
		if code != http.StatusNoContent {
			t.Fatalf("refs %d %s: %d %s", i, raw, code, out)
		}
		rows, _ := f.db.R.Query(`SELECT kind || ':' || ref_id FROM doc_refs WHERE board_id = ? ORDER BY 1`, board)
		var got []string
		for rows.Next() {
			var s string
			_ = rows.Scan(&s)
			got = append(got, s)
		}
		_ = rows.Close()
		want := ""
		if i == 0 {
			want = "media:m1,media:m2,unfurl:x1"
		}
		if strings.Join(got, ",") != want {
			t.Errorf("refs %d: stored %q, want %q", i, strings.Join(got, ","), want)
		}
	}
}
