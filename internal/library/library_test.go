package library_test

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/db"
	"github.com/Battleroid/loom/internal/purge"
	"github.com/Battleroid/loom/internal/testutil"
)

// Link previews come from internal/unfurl's fixtures; nothing here reaches
// the network.
const (
	xPost  = "https://x.com/NASA/status/2041707173428748594"
	igPost = "https://www.instagram.com/p/DUtJS9QEt0z/"
	ytLink = "https://youtu.be/dQw4w9WgXcQ"
)

type item struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Thumb     string `json:"thumb"`
	Source    string `json:"source"`
	URL       string `json:"url"`
	CreatedAt int64  `json:"createdAt"`
	Boards    int    `json:"boards"`
	Text      string `json:"text"`
}

type env struct {
	srv      *testutil.Server
	ann, bob *http.Client
	annID    string
	bobID    string
}

func newEnv(t *testing.T, opts ...testutil.Option) *env {
	t.Helper()
	fixtures, err := filepath.Abs("../unfurl/testdata/fixtures")
	if err != nil {
		t.Fatal(err)
	}
	opts = append([]testutil.Option{testutil.Env("UNFURL_FIXTURES", fixtures), testutil.Env("SYNC_INTERNAL_URL", "http://127.0.0.1:1")}, opts...)
	s := testutil.NewServer(t, opts...)
	ann := s.CreateUser(t, "ann", auth.RoleUser)
	bob := s.CreateUser(t, "bob", auth.RoleUser)
	return &env{srv: s, ann: s.SignIn(t, ann.ID), bob: s.SignIn(t, bob.ID), annID: ann.ID, bobID: bob.ID}
}

func (e *env) board(t *testing.T, owner string) string {
	t.Helper()
	ctx := context.Background()
	st := e.srv.App.Boards.Store()
	p, err := st.CreateProject(ctx, owner, "p "+time.Now().Format("150405.000000"), accounts.AuditEntry{})
	if err != nil {
		t.Fatal(err)
	}
	b, err := st.CreateBoard(ctx, p.ID, owner, "b", accounts.AuditEntry{})
	if err != nil {
		t.Fatal(err)
	}
	return b.ID
}

func (e *env) member(t *testing.T, board, user, role string) {
	t.Helper()
	if _, err := e.srv.App.DB.W.Exec(`INSERT INTO board_members (board_id, user_id, role, created_at, updated_at) VALUES (?, ?, ?, 0, 0)`, board, user, role); err != nil {
		t.Fatal(err)
	}
}

func (e *env) do(t *testing.T, c *http.Client, method, path string, body any) (int, string) {
	t.Helper()
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req := e.srv.Request(t, method, path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	res, text := testutil.Do(t, c, req)
	return res.StatusCode, text
}

func (e *env) saveURL(t *testing.T, c *http.Client, url string, want int) item {
	t.Helper()
	code, text := e.do(t, c, "POST", "/api/library/items", map[string]string{"url": url})
	if code != want {
		t.Fatalf("save %s: %d %s, want %d", url, code, text, want)
	}
	var it item
	if code < 300 {
		if err := json.Unmarshal([]byte(text), &it); err != nil {
			t.Fatal(err)
		}
	}
	return it
}

func (e *env) saveNode(t *testing.T, c *http.Client, board string, node map[string]any, want int) item {
	t.Helper()
	code, text := e.do(t, c, "POST", "/api/library/items", map[string]any{"node": node, "fromBoard": board})
	if code != want {
		t.Fatalf("save node: %d %s, want %d", code, text, want)
	}
	var it item
	if code < 300 {
		_ = json.Unmarshal([]byte(text), &it)
	}
	return it
}

func (e *env) list(t *testing.T, c *http.Client, query string) []item {
	t.Helper()
	code, text := e.do(t, c, "GET", "/api/library/items"+query, nil)
	if code != 200 {
		t.Fatalf("list: %d %s", code, text)
	}
	var out struct {
		Items []item `json:"items"`
		Next  string `json:"next"`
	}
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatal(err)
	}
	return out.Items
}

func (e *env) place(t *testing.T, c *http.Client, id, board string, want int) map[string]any {
	t.Helper()
	code, text := e.do(t, c, "POST", "/api/library/items/"+id+"/place", map[string]string{"board": board})
	if code != want {
		t.Fatalf("place: %d %s, want %d", code, text, want)
	}
	var n map[string]any
	if code == 200 {
		_ = json.Unmarshal([]byte(text), &n)
	}
	return n
}

func (e *env) get(t *testing.T, c *http.Client, path string) int {
	t.Helper()
	res, _ := testutil.Do(t, c, e.srv.Request(t, "GET", path, nil))
	return res.StatusCode
}

func noisePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	r := rand.New(rand.NewPCG(uint64(w), uint64(h)))
	for i := range img.Pix {
		img.Pix[i] = uint8(r.UintN(256))
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func solidPNG(c color.Color) []byte {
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

func (e *env) upload(t *testing.T, c *http.Client, board string, body []byte) string {
	t.Helper()
	req := e.srv.Request(t, "POST", "/api/boards/"+board+"/media", bytes.NewReader(body))
	req.Header.Set("X-Filename", "pic.png")
	res, text := testutil.Do(t, c, req)
	var m struct{ ID string }
	if res.StatusCode != 201 || json.Unmarshal([]byte(text), &m) != nil {
		t.Fatalf("upload: %d %s", res.StatusCode, text)
	}
	return m.ID
}

func (e *env) blobPath(t *testing.T, mediaID string) string {
	t.Helper()
	var sha string
	if err := e.srv.App.DB.R.QueryRow(`SELECT sha256 FROM media WHERE id = ?`, mediaID).Scan(&sha); err != nil {
		t.Fatal(err)
	}
	return e.srv.App.Media.BlobPath(sha)
}

func (e *env) assetPath(id string) string {
	return filepath.Join(e.srv.App.Cfg.FilesDir, "unfurl", id[:2], id)
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// ---- tests -----------------------------------------------------------------

// A URL is unfurled into a copy only its owner sees; the same URL again is
// the same item.
func TestSaveURLDedupAndOwnership(t *testing.T) {
	e := newEnv(t)
	it := e.saveURL(t, e.ann, xPost, http.StatusCreated)
	if it.Kind != "link" || it.Source != "x" || !strings.HasPrefix(it.Thumb, "/u/") || it.Boards != 0 || it.URL == "" {
		t.Fatalf("item %+v", it)
	}
	// The same post, spelled another way, is not saved twice.
	again := e.saveURL(t, e.ann, strings.Replace(xPost, "x.com", "twitter.com", 1)+"?s=20", http.StatusOK)
	if again.ID != it.ID {
		t.Fatalf("duplicate: %s vs %s", again.ID, it.ID)
	}
	if got := e.list(t, e.ann, ""); len(got) != 1 || got[0].ID != it.ID {
		t.Fatalf("ann's list %+v", got)
	}
	// Bob's library is his own, and he can't reach ann's.
	if got := e.list(t, e.bob, ""); len(got) != 0 {
		t.Fatalf("bob sees %+v", got)
	}
	if code := e.get(t, e.ann, it.Thumb); code != 200 {
		t.Fatalf("owner's thumb: %d", code)
	}
	if code := e.get(t, e.bob, it.Thumb); code != 404 {
		t.Fatalf("bob's look at ann's thumb: %d", code)
	}
	if code, _ := e.do(t, e.bob, "DELETE", "/api/library/items/"+it.ID, nil); code != 404 {
		t.Fatalf("bob deletes: %d", code)
	}
	bobBoard := e.board(t, e.bobID)
	e.place(t, e.bob, it.ID, bobBoard, http.StatusNotFound)
	// Bob saving the same URL gets his own item.
	if b := e.saveURL(t, e.bob, xPost, http.StatusCreated); b.ID == it.ID {
		t.Fatal("bob got ann's item")
	}
	// Guests and strangers get nothing.
	anon := e.srv.Client()
	if code, _ := e.do(t, anon, "GET", "/api/library/items", nil); code != 401 {
		t.Fatalf("anonymous list: %d", code)
	}
	if code, _ := e.do(t, anon, "POST", "/api/library/items", map[string]string{"url": xPost}); code != 401 {
		t.Fatalf("anonymous save: %d", code)
	}
	if code := e.get(t, anon, it.Thumb); code == 200 {
		t.Fatal("anonymous thumb")
	}
	// Bad input.
	e.saveURL(t, e.ann, "javascript:alert(1)", http.StatusUnprocessableEntity)
	if code, _ := e.do(t, e.ann, "POST", "/api/library/items", map[string]string{}); code != 400 {
		t.Fatalf("empty body: %d", code)
	}
	if code, _ := e.do(t, e.ann, "GET", "/api/library/items?kind=board", nil); code != 400 {
		t.Fatalf("bad kind: %d", code)
	}
}

// Placing needs editor on the board, copies the file or shares the preview
// with the board, and counts the board once.
func TestPlace(t *testing.T) {
	e := newEnv(t)
	annBoard := e.board(t, e.annID)
	other := e.board(t, e.annID)
	link := e.saveURL(t, e.ann, igPost, http.StatusCreated)
	mid := e.upload(t, e.ann, annBoard, noisePNG(t, 40, 30))
	pic := e.saveNode(t, e.ann, annBoard, map[string]any{"type": "image", "x": 10, "y": 20, "w": 400, "h": 300, "z": 3, "caption": "the rack, front",
		"data": map[string]any{"mediaId": mid, "name": "pic.png", "captionStyle": "below", "mediaH": 280}}, http.StatusCreated)
	if pic.Kind != "image" || pic.Source != "board" || !strings.HasPrefix(pic.Thumb, "/library/m/") || pic.Text != "the rack, front" {
		t.Fatalf("image item %+v", pic)
	}

	// The link becomes a link node that shows the item's preview.
	n := e.place(t, e.ann, link.ID, other, http.StatusOK)
	d := n["data"].(map[string]any)
	if n["type"] != "link" || d["unfurlId"] == nil || d["show"] != nil || n["x"] != nil || n["by"] != e.annID {
		t.Fatalf("link node %+v", n)
	}
	if code := e.get(t, e.ann, "/api/unfurl/"+d["unfurlId"].(string)+"?board="+other); code != 200 {
		t.Fatalf("board can't load the preview: %d", code)
	}
	// Placing again works and still counts one board.
	e.place(t, e.ann, link.ID, other, http.StatusOK)
	if got := e.list(t, e.ann, "?kind=link"); len(got) != 1 || got[0].Boards != 1 {
		t.Fatalf("after place %+v", got)
	}
	if got := e.list(t, e.ann, "?unused=1"); len(got) != 1 || got[0].ID != pic.ID {
		t.Fatalf("unused %+v", got)
	}

	// The image is a new media row on the board, sharing the blob; the
	// caption and its layout come along.
	n = e.place(t, e.ann, pic.ID, other, http.StatusOK)
	d = n["data"].(map[string]any)
	newID, _ := d["mediaId"].(string)
	if newID == "" || newID == mid || n["caption"] != "the rack, front" || d["captionStyle"] != "below" || d["mediaH"] != 280.0 || n["w"] != 400.0 {
		t.Fatalf("image node %+v", n)
	}
	var board string
	if err := e.srv.App.DB.R.QueryRow(`SELECT board_id FROM media WHERE id = ?`, newID).Scan(&board); err != nil || board != other {
		t.Fatalf("copy on %q %v", board, err)
	}
	if e.blobPath(t, newID) != e.blobPath(t, mid) {
		t.Fatal("the copy has its own blob")
	}
	if code := e.get(t, e.ann, "/m/"+newID); code != 200 {
		t.Fatalf("placed media: %d", code)
	}

	// Access: a viewer can't place; someone with no access gets 404.
	e.member(t, other, e.bobID, "viewer")
	bl := e.saveURL(t, e.bob, xPost, http.StatusCreated)
	e.place(t, e.bob, bl.ID, other, http.StatusForbidden)
	e.place(t, e.bob, bl.ID, annBoard, http.StatusNotFound)
	e.place(t, e.bob, bl.ID, "aaaaaaaaaaaaaaaa", http.StatusNotFound)
	e.member(t, annBoard, e.bobID, "editor")
	e.place(t, e.bob, bl.ID, annBoard, http.StatusOK)
}

// Saving a node needs viewer on its board, and its media must be that
// board's: ids from elsewhere are refused.
func TestSaveFromNode(t *testing.T) {
	e := newEnv(t)
	annBoard := e.board(t, e.annID)
	secret := e.board(t, e.annID)
	bobBoard := e.board(t, e.bobID)
	secretMedia := e.upload(t, e.ann, secret, solidPNG(color.RGBA{1, 2, 3, 255}))
	e.member(t, annBoard, e.bobID, "viewer")

	// A viewer may save a note; a stranger to the board gets 404.
	note := e.saveNode(t, e.bob, annBoard, map[string]any{"type": "note", "text": "# Moodboard ideas\nmore", "w": 240, "h": 180}, http.StatusCreated)
	if note.Kind != "note" || note.Title != "Moodboard ideas" || note.Source != "board" {
		t.Fatalf("note %+v", note)
	}
	e.saveNode(t, e.bob, secret, map[string]any{"type": "note", "text": "x"}, http.StatusNotFound)

	// Media from a board the caller can't see, named under a board they can.
	e.saveNode(t, e.bob, annBoard, map[string]any{"type": "image", "data": map[string]any{"mediaId": secretMedia}}, http.StatusNotFound)
	e.saveNode(t, e.bob, bobBoard, map[string]any{"type": "image", "data": map[string]any{"mediaId": secretMedia}}, http.StatusNotFound)
	e.saveNode(t, e.bob, secret, map[string]any{"type": "image", "data": map[string]any{"mediaId": secretMedia}}, http.StatusNotFound)

	// A link node whose preview belongs to another board is fetched afresh,
	// not copied from that board.
	var secretUnfurl string
	{
		code, text := e.do(t, e.ann, "POST", "/api/unfurl", map[string]string{"url": ytLink, "board": secret})
		if code != 200 {
			t.Fatalf("unfurl: %d %s", code, text)
		}
		var u struct{ ID string }
		_ = json.Unmarshal([]byte(text), &u)
		secretUnfurl = u.ID
	}
	li := e.saveNode(t, e.bob, annBoard, map[string]any{"type": "link", "data": map[string]any{"url": ytLink, "unfurlId": secretUnfurl, "show": "media"}}, http.StatusCreated)
	var held string
	_ = e.srv.App.DB.R.QueryRow(`SELECT unfurl_id FROM library_items WHERE id = ?`, li.ID).Scan(&held)
	if held == "" || held == secretUnfurl {
		t.Fatalf("held preview %q", held)
	}
	// From its own board, a link node's preview is copied.
	code, text := e.do(t, e.ann, "POST", "/api/unfurl", map[string]string{"url": igPost, "board": annBoard})
	if code != 200 {
		t.Fatalf("unfurl: %d %s", code, text)
	}
	var shown struct{ ID string }
	_ = json.Unmarshal([]byte(text), &shown)
	cp := e.saveNode(t, e.ann, annBoard, map[string]any{"type": "link", "data": map[string]any{"url": igPost, "unfurlId": shown.ID}}, http.StatusCreated)
	_ = e.srv.App.DB.R.QueryRow(`SELECT unfurl_id FROM library_items WHERE id = ?`, cp.ID).Scan(&held)
	if held == shown.ID || held == "" || !strings.HasPrefix(cp.Thumb, "/u/") {
		t.Fatalf("copied preview %q, item %+v", held, cp)
	}
	var key string
	_ = e.srv.App.DB.R.QueryRow(`SELECT url_key FROM unfurls WHERE id = ?`, held).Scan(&key)
	if key != "lib:"+held {
		t.Fatalf("private key %q", key)
	}
	// Junk.
	e.saveNode(t, e.ann, annBoard, map[string]any{"type": "frame"}, http.StatusBadRequest)
	e.saveNode(t, e.ann, annBoard, map[string]any{"type": "link", "data": map[string]any{"url": "ftp://x"}}, http.StatusUnprocessableEntity)
}

// The quota is checked before a fetch and with what it brought.
func TestQuota(t *testing.T) {
	e := newEnv(t, testutil.Env("MAX_LIBRARY_BYTES", "6000"))
	b := e.board(t, e.annID)
	big := e.upload(t, e.ann, b, noisePNG(t, 64, 64)) // > 6000 bytes of noise
	e.saveNode(t, e.ann, b, map[string]any{"type": "image", "data": map[string]any{"mediaId": big}}, http.StatusRequestEntityTooLarge)
	small := e.upload(t, e.ann, b, solidPNG(color.RGBA{9, 9, 9, 255}))
	e.saveNode(t, e.ann, b, map[string]any{"type": "image", "data": map[string]any{"mediaId": small}}, http.StatusCreated)
	// A link whose pictures don't fit keeps its text, not the pictures.
	it := e.saveURL(t, e.ann, xPost, http.StatusCreated)
	if it.Thumb != "" {
		t.Fatalf("thumb %q past the quota", it.Thumb)
	}
	// A full library takes nothing more.
	if _, err := e.srv.App.DB.W.Exec(`UPDATE library_media SET size = 6000`); err != nil {
		t.Fatal(err)
	}
	e.saveURL(t, e.ann, igPost, http.StatusRequestEntityTooLarge)
	e.saveNode(t, e.ann, b, map[string]any{"type": "note", "text": "still fine"}, http.StatusCreated)
}

// Items keep their files through GC and board purges, and deleting an item
// frees them unless a board still uses them.
func TestGCAndDelete(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	b := e.board(t, e.annID)
	keep := e.board(t, e.annID)
	mid := e.upload(t, e.ann, b, solidPNG(color.RGBA{200, 10, 10, 255}))
	blob := e.blobPath(t, mid)
	pic := e.saveNode(t, e.ann, b, map[string]any{"type": "image", "data": map[string]any{"mediaId": mid}}, http.StatusCreated)
	link := e.saveURL(t, e.ann, xPost, http.StatusCreated)
	asset := e.assetPath(strings.TrimPrefix(link.Thumb, "/u/"))
	solo := e.saveURL(t, e.ann, igPost, http.StatusCreated)
	soloAsset := e.assetPath(strings.TrimPrefix(solo.Thumb, "/u/"))

	// Old enough for every grace period, and orphaned long ago.
	old := db.Millis(time.Now().Add(-60 * 24 * time.Hour))
	if _, err := e.srv.App.DB.W.Exec(`UPDATE unfurls SET created_at = ?, orphaned_at = ?`, old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := e.srv.App.Unfurl.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := e.srv.App.Media.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	var orphaned int
	_ = e.srv.App.DB.R.QueryRow(`SELECT count(*) FROM unfurls WHERE orphaned_at IS NOT NULL AND url_key LIKE 'lib:%'`).Scan(&orphaned)
	if orphaned != 0 || !exists(asset) || !exists(soloAsset) {
		t.Fatalf("GC touched the library: orphaned %d, assets %v %v", orphaned, exists(asset), exists(soloAsset))
	}

	// Purging the board the picture came from leaves the item's file.
	e.place(t, e.ann, link.ID, keep, http.StatusOK)
	if code, _ := e.do(t, e.ann, "DELETE", "/api/boards/"+b, nil); code != 204 {
		t.Fatalf("delete board: %d", code)
	}
	_, _ = e.srv.App.DB.W.Exec(`UPDATE boards SET deleted_at = ? WHERE id = ?`, old, b)
	pr := purge.New(purge.Deps{DB: e.srv.App.DB, Log: e.srv.App.Log, Media: e.srv.App.Media, Unfurls: e.srv.App.Unfurl, Retention: 30 * 24 * time.Hour})
	if st, err := pr.Sweep(ctx); err != nil || st.Boards != 1 {
		t.Fatalf("purge %+v %v", st, err)
	}
	if !exists(blob) {
		t.Fatal("the purge unlinked a blob the library holds")
	}
	if code := e.get(t, e.ann, pic.Thumb); code != 200 {
		t.Fatalf("item thumb after the purge: %d", code)
	}

	// Deleting the picture frees its blob (nothing else has it).
	if code, _ := e.do(t, e.ann, "DELETE", "/api/library/items/"+pic.ID, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if exists(blob) {
		t.Fatal("blob kept after the last user went")
	}
	if code, _ := e.do(t, e.ann, "DELETE", "/api/library/items/"+pic.ID, nil); code != 404 {
		t.Fatalf("delete twice: %d", code)
	}
	// The placed link's preview stays for the board; the unplaced one goes.
	for _, id := range []string{link.ID, solo.ID} {
		if code, _ := e.do(t, e.ann, "DELETE", "/api/library/items/"+id, nil); code != 204 {
			t.Fatalf("delete %s: %d", id, code)
		}
	}
	if !exists(asset) {
		t.Fatal("a board's preview went with the library item")
	}
	if exists(soloAsset) {
		t.Fatal("an unused preview outlived its item")
	}
	if got := e.list(t, e.ann, ""); len(got) != 0 {
		t.Fatalf("left %+v", got)
	}
}

// The page lists the items with their state, and only the owner's.
func TestPage(t *testing.T) {
	e := newEnv(t)
	b := e.board(t, e.annID)
	it := e.saveURL(t, e.ann, xPost, http.StatusCreated)
	e.saveNode(t, e.ann, b, map[string]any{"type": "note", "text": "plain note"}, http.StatusCreated)
	res, text := testutil.Do(t, e.ann, e.srv.Request(t, "GET", "/library", nil))
	if res.StatusCode != 200 || !strings.Contains(text, `data-item-id="`+it.ID+`"`) || !strings.Contains(text, "Unused") || !strings.Contains(text, "plain note") {
		t.Fatalf("page %d", res.StatusCode)
	}
	if !strings.Contains(text, `data-nav-library`) || strings.Contains(text, "style=") {
		t.Fatal("page chrome")
	}
	_, text = testutil.Do(t, e.bob, e.srv.Request(t, "GET", "/library", nil))
	if strings.Contains(text, it.ID) || !strings.Contains(text, `data-library-empty="none"`) {
		t.Fatal("bob's page shows ann's item")
	}
	_, text = testutil.Do(t, e.ann, e.srv.Request(t, "GET", "/library?q=nothing-like-this", nil))
	if !strings.Contains(text, `data-library-empty="filtered"`) {
		t.Fatal("no-match state")
	}
}

// A link with no fixture (a fetch that fails) is still saved, as a plain card.
func TestUnreachableLinkStillSaves(t *testing.T) {
	e := newEnv(t)
	it := e.saveURL(t, e.ann, "https://x.com/someone/status/1234567890123", http.StatusCreated)
	if it.Kind != "link" || it.Source != "x" || it.Thumb != "" || it.URL == "" {
		t.Fatalf("item %+v", it)
	}
}

// Pages follow the cursor, newest first, and end with an empty next.
func TestPaging(t *testing.T) {
	e := newEnv(t)
	b := e.board(t, e.annID)
	var want []string
	for i := range 3 {
		it := e.saveNode(t, e.ann, b, map[string]any{"type": "note", "text": "note " + string(rune('a'+i))}, http.StatusCreated)
		want = append([]string{it.ID}, want...)
		time.Sleep(2 * time.Millisecond) // distinct createdAt
	}
	var got []string
	cursor := ""
	for range 4 {
		code, text := e.do(t, e.ann, "GET", "/api/library/items?limit=1&cursor="+cursor, nil)
		if code != 200 {
			t.Fatalf("page: %d %s", code, text)
		}
		var page struct {
			Items []item `json:"items"`
			Next  string `json:"next"`
		}
		_ = json.Unmarshal([]byte(text), &page)
		for _, it := range page.Items {
			got = append(got, it.ID)
		}
		if cursor = page.Next; cursor == "" {
			break
		}
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("pages %v, want %v", got, want)
	}
	if code, _ := e.do(t, e.ann, "GET", "/api/library/items?cursor=nonsense", nil); code != 400 {
		t.Fatalf("bad cursor: %d", code)
	}
	if code, _ := e.do(t, e.ann, "GET", "/api/library/items?limit=0", nil); code != 400 {
		t.Fatalf("bad limit: %d", code)
	}
}

// A full board takes no placed picture or preview; an item's file is a plain
// 404 to anyone but its owner, signed in or not.
func TestPlaceOnFullBoardAndFileAccess(t *testing.T) {
	e := newEnv(t, testutil.Env("MAX_BOARD_BYTES", "300"))
	b := e.board(t, e.annID)
	mid := e.upload(t, e.ann, b, solidPNG(color.RGBA{3, 4, 5, 255}))
	pic := e.saveNode(t, e.ann, b, map[string]any{"type": "image", "data": map[string]any{"mediaId": mid}}, http.StatusCreated)
	link := e.saveURL(t, e.ann, xPost, http.StatusCreated)
	if link.Thumb == "" {
		t.Fatal("the library's own quota should not limit this link")
	}
	full := e.board(t, e.annID)
	if _, err := e.srv.App.DB.W.Exec(`INSERT INTO media (id, board_id, sha256, kind, mime, size, name, created_at) VALUES ('ffffffffffffffff', ?, ?, 'file', 'text/plain', 290, 'x', 0)`,
		full, strings.Repeat("a", 64)); err != nil {
		t.Fatal(err)
	}
	e.place(t, e.ann, pic.ID, full, http.StatusRequestEntityTooLarge)
	e.place(t, e.ann, link.ID, full, http.StatusRequestEntityTooLarge)

	if code := e.get(t, e.ann, pic.Thumb); code != 200 {
		t.Fatalf("owner: %d", code)
	}
	for name, c := range map[string]*http.Client{"bob": e.bob, "anonymous": e.srv.Client()} {
		if code := e.get(t, c, pic.Thumb); code != 404 {
			t.Fatalf("%s: %d", name, code)
		}
		if code := e.get(t, c, strings.TrimSuffix(pic.Thumb, "/thumb")); code != 404 {
			t.Fatalf("%s original: %d", name, code)
		}
	}
}

// A key with library:write may save URLs, and nothing else: not the node
// form, not delete, not place, not an item's file. library:read lists.
func TestKeys(t *testing.T) {
	e := newEnv(t)
	b := e.board(t, e.annID)
	mint := func(scopes ...string) string {
		code, text := e.do(t, e.ann, "POST", "/api/me/keys", map[string]any{"name": "k " + strings.Join(scopes, ","), "scopes": scopes})
		var m struct{ Token string }
		if code != 201 || json.Unmarshal([]byte(text), &m) != nil || m.Token == "" {
			t.Fatalf("mint: %d %s", code, text)
		}
		return m.Token
	}
	write, read := mint("library:write"), mint("library:read")
	bare := e.srv.Client()
	bare.Jar = nil
	call := func(token, method, path string, body any) (int, string) {
		t.Helper()
		var rd *bytes.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			rd = bytes.NewReader(raw)
		} else {
			rd = bytes.NewReader(nil)
		}
		req := e.srv.Request(t, method, path, rd)
		req.Header.Set("Authorization", "Bearer "+token)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		res, text := testutil.Do(t, bare, req)
		return res.StatusCode, text
	}

	code, text := call(write, "POST", "/api/library/items", map[string]string{"url": xPost})
	var it item
	if code != 201 || json.Unmarshal([]byte(text), &it) != nil || it.Kind != "link" {
		t.Fatalf("key save: %d %s", code, text)
	}
	if code, _ := call(write, "POST", "/api/library/items", map[string]string{"url": xPost}); code != 200 {
		t.Fatalf("key duplicate: %d", code)
	}
	if got := e.list(t, e.ann, ""); len(got) != 1 || got[0].ID != it.ID {
		t.Fatalf("the key's item is not the owner's: %+v", got)
	}
	if code, text := call(write, "POST", "/api/library/items", map[string]any{"node": map[string]any{"type": "note", "text": "x"}, "fromBoard": b}); code != 403 {
		t.Fatalf("key node form: %d %s", code, text)
	}
	if code, _ := call(write, "DELETE", "/api/library/items/"+it.ID, nil); code != 403 {
		t.Fatalf("key delete: %d", code)
	}
	if code, _ := call(write, "POST", "/api/library/items/"+it.ID+"/place", map[string]string{"board": b}); code != 403 {
		t.Fatalf("key place: %d", code)
	}
	if code, _ := call(write, "GET", "/api/library/items", nil); code != 403 {
		t.Fatalf("write key lists: %d", code)
	}
	if code, _ := call(read, "POST", "/api/library/items", map[string]string{"url": igPost}); code != 403 {
		t.Fatalf("read key saves: %d", code)
	}
	if code, text := call(read, "GET", "/api/library/items?limit=1", nil); code != 200 || !strings.Contains(text, it.ID) {
		t.Fatalf("read key list: %d %s", code, text)
	}
	if code, _ := call(write, "GET", "/library", nil); code != 403 {
		t.Fatalf("key page: %d", code)
	}
	if got := e.list(t, e.ann, ""); len(got) != 1 {
		t.Fatalf("after the key's tries %+v", got)
	}
}
