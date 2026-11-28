package boards_test

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"strings"
	"testing"

	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/boards"
	"github.com/Battleroid/loom/internal/testutil"
)

func previewPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			m.Set(x, y, color.RGBA{uint8(x), uint8(y), 200, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, m); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// Editors upload a board's preview; the server stores its own 640x400 JPEG,
// serves it to the board's viewers only, and lists it on the projects page.
func TestBoardPreview(t *testing.T) {
	s := testutil.NewServer(t, testutil.Env("SYNC_INTERNAL_URL", "http://127.0.0.1:1"))
	ctx := context.Background()
	ann := s.CreateUser(t, "ann", auth.RoleUser)
	vic := s.CreateUser(t, "vic", auth.RoleUser)
	bob := s.CreateUser(t, "bob", auth.RoleUser)
	bs := boards.NewStore(s.App.DB)
	p, _ := bs.CreateProject(ctx, ann.ID, "Shoot", accounts.AuditEntry{})
	b, _ := bs.CreateBoard(ctx, p.ID, ann.ID, "Moodboard", accounts.AuditEntry{})
	if _, err := s.App.DB.W.Exec(`INSERT INTO project_members (project_id, user_id, role, created_at, updated_at) VALUES (?, ?, 'viewer', 0, 0)`, p.ID, vic.ID); err != nil {
		t.Fatal(err)
	}
	ac, vc, bc := s.SignIn(t, ann.ID), s.SignIn(t, vic.ID), s.SignIn(t, bob.ID)
	url := "/api/boards/" + b.ID + "/preview"

	put := func(c *http.Client, body []byte, items string) int {
		t.Helper()
		req := s.Request(t, "PUT", url, bytes.NewReader(body))
		req.Header.Set("Accept", "application/json")
		if items != "" {
			req.Header.Set(boards.ItemsHeader, items)
		}
		res, _ := testutil.Do(t, c, req)
		return res.StatusCode
	}
	get := func(c *http.Client, path string) (*http.Response, string) {
		t.Helper()
		return testutil.Do(t, c, s.Request(t, "GET", path, nil))
	}
	stale := func() bool {
		t.Helper()
		v, err := bs.PreviewStale(ctx, b.ID)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}

	if !stale() {
		t.Error("a board with no preview is not stale")
	}
	if !strings.Contains(page(t, s, ac, "/b/"+b.ID), "data-preview-stale") {
		t.Error("the editor's board page does not ask for a preview")
	}
	if strings.Contains(page(t, s, vc, "/b/"+b.ID), "data-preview-stale") {
		t.Error("a viewer's board page asks for a preview")
	}
	if home := page(t, s, ac, "/"); !strings.Contains(home, "pb-coll__cover--empty") || strings.Contains(home, "data-board-preview") {
		t.Error("an empty board without a preview has no empty cover")
	}

	img := previewPNG(t, 640, 400)
	for _, c := range []struct {
		name   string
		c      *http.Client
		body   []byte
		status int
	}{
		{"stranger", bc, img, 404},
		{"anonymous", s.Client(), img, 401},
		{"viewer", vc, img, 403},
		{"not an image", ac, []byte("<svg></svg>"), 415},
		{"too small", ac, previewPNG(t, 8, 8), 422},
		{"too large", ac, previewPNG(t, 2000, 1250), 422},
		{"too many bytes", ac, append(img, make([]byte, boards.MaxPreview)...), 413},
	} {
		if st := put(c.c, c.body, ""); st != c.status {
			t.Errorf("%s: %d, want %d", c.name, st, c.status)
		}
	}
	if res, _ := get(ac, "/b/"+b.ID+"/preview"); res.StatusCode != 404 {
		t.Errorf("no preview yet: %d", res.StatusCode)
	}

	// A wider upload is cropped to 16:10 and stored at 640x400.
	if st := put(ac, previewPNG(t, 1000, 400), "7"); st != 204 {
		t.Fatalf("editor upload: %d", st)
	}
	if stale() {
		t.Error("stale right after an upload")
	}
	home := page(t, s, ac, "/")
	i := strings.Index(home, `src="/b/`+b.ID+`/preview?v=`)
	if i < 0 || !strings.Contains(home, "data-board-preview") || !strings.Contains(home, "<span>7 items</span>") {
		t.Fatal("the home page lacks the preview or its item count")
	}
	src := home[i+5 : i+5+strings.Index(home[i+5:], `"`)]
	res, body := get(vc, src)
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "image/jpeg" || !strings.Contains(res.Header.Get("Cache-Control"), "immutable") {
		t.Fatalf("viewer GET %s: %d %q %q", src, res.StatusCode, res.Header.Get("Content-Type"), res.Header.Get("Cache-Control"))
	}
	m, err := jpeg.Decode(strings.NewReader(body))
	if err != nil || m.Bounds().Dx() != boards.PreviewW || m.Bounds().Dy() != boards.PreviewH {
		t.Fatalf("stored preview: %v %v", err, m)
	}
	if res, _ := get(vc, "/b/"+b.ID+"/preview?v=old"); res.Header.Get("Cache-Control") != "private, no-cache" {
		t.Errorf("an old version is cached: %q", res.Header.Get("Cache-Control"))
	}
	for name, c := range map[string]*http.Client{"stranger": bc, "anonymous": s.Client()} {
		if res, _ := get(c, src); res.StatusCode != 404 {
			t.Errorf("%s GET: %d, want 404", name, res.StatusCode)
		}
	}

	// The doc moves on: the preview is stale until the next upload.
	if _, err := s.App.DB.W.Exec(`UPDATE board_docs SET last_seq = 3 WHERE board_id = ?`, b.ID); err != nil {
		t.Fatal(err)
	}
	if !stale() {
		t.Error("not stale after the doc moved on")
	}

	// An emptied board drops its preview.
	req := s.Request(t, "DELETE", url, nil)
	req.Header.Set("Accept", "application/json")
	if res, _ := testutil.Do(t, vc, req); res.StatusCode != 403 {
		t.Errorf("viewer DELETE: %d", res.StatusCode)
	}
	req = s.Request(t, "DELETE", url, nil)
	req.Header.Set("Accept", "application/json")
	if res, _ := testutil.Do(t, ac, req); res.StatusCode != 204 {
		t.Errorf("editor DELETE: %d", res.StatusCode)
	}
	if res, _ := get(ac, src); res.StatusCode != 404 {
		t.Errorf("deleted preview still served: %d", res.StatusCode)
	}

	// Deleting the board ends its preview.
	if st := put(ac, img, "1"); st != 204 {
		t.Fatalf("upload: %d", st)
	}
	req = s.Request(t, "DELETE", "/api/boards/"+b.ID, nil)
	req.Header.Set("Accept", "application/json")
	if res, _ := testutil.Do(t, ac, req); res.StatusCode != 204 {
		t.Fatalf("delete board: %d", res.StatusCode)
	}
	if res, _ := get(ac, "/b/"+b.ID+"/preview"); res.StatusCode != 404 {
		t.Errorf("a deleted board's preview: %d", res.StatusCode)
	}
	if st := put(ac, img, ""); st != 404 {
		t.Errorf("upload to a deleted board: %d", st)
	}
}
