package purge_test

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/boards"
	"github.com/Battleroid/loom/internal/db"
	"github.com/Battleroid/loom/internal/purge"
	"github.com/Battleroid/loom/internal/testutil"
)

func pngOf(c color.Color) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for x := range 8 {
		for y := range 8 {
			img.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

type media struct{ ID, URL string }

func upload(t *testing.T, s *testutil.Server, c *http.Client, board string, body []byte) media {
	t.Helper()
	req := s.Request(t, "POST", "/api/boards/"+board+"/media", bytes.NewReader(body))
	req.Header.Set("X-Filename", "a.png")
	res, text := testutil.Do(t, c, req)
	var m media
	if res.StatusCode != 201 || json.Unmarshal([]byte(text), &m) != nil {
		t.Fatalf("upload: %d %s", res.StatusCode, text)
	}
	return m
}

type unfurlOut struct {
	ID    string
	Media []struct{ URL string }
}

func unfurl(t *testing.T, s *testutil.Server, c *http.Client, board, url string) unfurlOut {
	t.Helper()
	b, _ := json.Marshal(map[string]string{"url": url, "board": board})
	req := s.Request(t, "POST", "/api/unfurl", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	res, text := testutil.Do(t, c, req)
	var u unfurlOut
	if res.StatusCode != 200 || json.Unmarshal([]byte(text), &u) != nil || len(u.Media) == 0 {
		t.Fatalf("unfurl: %d %s", res.StatusCode, text)
	}
	return u
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// A board deleted longer ago than the retention goes for good, with its
// rows, the blobs and previews no other board uses; everything shared with
// a live board, and boards deleted more recently, stay.
func TestPurgeDeletedBoards(t *testing.T) {
	fixtures, _ := filepath.Abs("../unfurl/testdata/fixtures")
	s := testutil.NewServer(t, testutil.Env("UNFURL_FIXTURES", fixtures), testutil.Env("SYNC_INTERNAL_URL", "http://127.0.0.1:1"))
	ctx := context.Background()
	ann := s.CreateUser(t, "ann", auth.RoleUser)
	ac := s.SignIn(t, ann.ID)
	bs := boards.NewStore(s.App.DB)
	p, _ := bs.CreateProject(ctx, ann.ID, "P", accounts.AuditEntry{})
	mk := func(name string) string {
		b, err := bs.CreateBoard(ctx, p.ID, ann.ID, name, accounts.AuditEntry{})
		if err != nil {
			t.Fatal(err)
		}
		return b.ID
	}
	old, kept, recent := mk("old"), mk("kept"), mk("recent")

	shared := pngOf(color.RGBA{200, 10, 10, 255})
	only := pngOf(color.RGBA{10, 200, 10, 255})
	sharedM := upload(t, s, ac, old, shared)
	upload(t, s, ac, kept, shared)
	onlyM := upload(t, s, ac, old, only)
	upload(t, s, ac, recent, pngOf(color.RGBA{10, 10, 200, 255}))
	solo := unfurl(t, s, ac, old, "https://x.com/NASA/status/2041707173428748594")
	both := unfurl(t, s, ac, old, "https://www.instagram.com/p/DUtJS9QEt0z/")
	unfurl(t, s, ac, kept, "https://www.instagram.com/p/DUtJS9QEt0z/")
	if _, err := s.App.DB.W.Exec(`INSERT INTO doc_refs (board_id, kind, ref_id) VALUES (?, 'unfurl', ?)`, old, solo.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.App.DB.W.Exec(`INSERT INTO share_links (id, board_id, kind, token_hash, created_at) VALUES ('aaaaaaaaaaaaaaaa', ?, 'view', x'00', 0)`, old); err != nil {
		t.Fatal(err)
	}

	for _, b := range []string{old, recent} {
		req := s.Request(t, "DELETE", "/api/boards/"+b, nil)
		if res, _ := testutil.Do(t, ac, req); res.StatusCode != 204 {
			t.Fatalf("delete: %d", res.StatusCode)
		}
	}
	s.App.DB.W.Exec(`UPDATE boards SET deleted_at = ? WHERE id = ?`, db.Millis(time.Now().Add(-31*24*time.Hour)), old)

	files := s.App.Cfg.FilesDir
	blob := func(m media) string {
		var sha string
		_ = s.App.DB.R.QueryRow(`SELECT sha256 FROM media WHERE id = ?`, m.ID).Scan(&sha)
		return filepath.Join(files, "media", sha[:2], sha)
	}
	asset := func(u unfurlOut) string {
		id := strings.TrimPrefix(u.Media[0].URL, "/u/")
		return filepath.Join(files, "unfurl", id[:2], id)
	}
	sharedBlob, onlyBlob := blob(sharedM), blob(onlyM)
	soloAsset, bothAsset := asset(solo), asset(both)
	for _, f := range []string{sharedBlob, onlyBlob, soloAsset, bothAsset} {
		if !exists(f) {
			t.Fatalf("missing before the purge: %s", f)
		}
	}

	// No retention: nothing happens.
	if st, err := purge.New(purge.Deps{DB: s.App.DB, Log: s.App.Log, Media: s.App.Media, Unfurls: s.App.Unfurl}).Sweep(ctx); err != nil || st != (purge.Stats{}) {
		t.Fatalf("retention 0: %+v %v", st, err)
	}
	pr := purge.New(purge.Deps{DB: s.App.DB, Log: s.App.Log, Media: s.App.Media, Unfurls: s.App.Unfurl, Retention: 30 * 24 * time.Hour})
	st, err := pr.Sweep(ctx)
	if err != nil || st != (purge.Stats{Boards: 1, Media: 2, Blobs: 1, Unfurls: 1}) {
		t.Fatalf("sweep: %+v %v", st, err)
	}
	count := func(q string, args ...any) int {
		var n int
		if err := s.App.DB.R.QueryRow(q, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for q, want := range map[string]int{
		`SELECT count(*) FROM boards WHERE id = '` + old + `'`:                            1,
		`SELECT count(*) FROM board_docs WHERE board_id = '` + old + `'`:                  1,
		`SELECT count(*) FROM media WHERE board_id = '` + old + `'`:                       1,
		`SELECT count(*) FROM share_links WHERE board_id = '` + old + `'`:                 1,
		`SELECT count(*) FROM doc_refs WHERE board_id = '` + old + `'`:                    1,
		`SELECT count(*) FROM unfurl_boards WHERE board_id = '` + old + `'`:               1,
		`SELECT count(*) FROM unfurls WHERE id = '` + solo.ID + `'`:                       1,
		`SELECT count(*) FROM boards WHERE id IN ('` + kept + `', '` + recent + `')`:      2,
		`SELECT count(*) FROM media WHERE board_id IN ('` + kept + `', '` + recent + `')`: 2,
		`SELECT count(*) FROM unfurls WHERE id = '` + both.ID + `'`:                       1,
	} {
		// The first group must be gone (0), the rest kept as counted.
		gone := strings.Contains(q, "'"+old+"'") || strings.Contains(q, "'"+solo.ID+"'")
		if gone {
			want = 0
		}
		if got := count(q); got != want {
			t.Errorf("%s: %d, want %d", q, got, want)
		}
	}
	if !exists(sharedBlob) || exists(onlyBlob) || exists(soloAsset) || !exists(bothAsset) {
		t.Errorf("files: shared %v only %v solo %v both %v", exists(sharedBlob), exists(onlyBlob), exists(soloAsset), exists(bothAsset))
	}
	// The kept board still serves its media and preview.
	if res, _ := testutil.Do(t, ac, s.Request(t, "GET", both.Media[0].URL, nil)); res.StatusCode != 200 {
		t.Errorf("kept preview: %d", res.StatusCode)
	}
	if st, _ := pr.Sweep(ctx); st != (purge.Stats{}) {
		t.Errorf("second sweep: %+v", st)
	}
}
