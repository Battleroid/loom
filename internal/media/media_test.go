package media_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/db"
	"github.com/Battleroid/loom/internal/media"
	"github.com/Battleroid/loom/internal/testutil"
)

// ---- fixtures ---------------------------------------------------------------

func pngBytes(t testing.TB, w, h int, alpha bool) []byte {
	t.Helper()
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			a := uint8(255)
			if alpha && x < w/2 {
				a = 40
			}
			m.SetNRGBA(x, y, color.NRGBA{uint8(x), uint8(y), 120, a})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func gifBytes(t testing.TB, w, h, frames int) []byte {
	t.Helper()
	pal := color.Palette{color.Black, color.White, color.RGBA{200, 80, 40, 255}}
	g := &gif.GIF{}
	for f := 0; f < frames; f++ {
		m := image.NewPaletted(image.Rect(0, 0, w, h), pal)
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				m.SetColorIndex(x, y, uint8((x/8+y/8+f)%3))
			}
		}
		g.Image = append(g.Image, m)
		g.Delay = append(g.Delay, 10)
	}
	var b bytes.Buffer
	if err := gif.EncodeAll(&b, g); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// jpegOriented is a w x h JPEG whose EXIF says it displays turned (o = 6:
// rotate 90 clockwise), as phone cameras write them.
func jpegOriented(t testing.TB, w, h int, o uint16) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	var tiff bytes.Buffer
	tiff.WriteString("MM\x00\x2a\x00\x00\x00\x08")
	_ = binary.Write(&tiff, binary.BigEndian, uint16(1))                       // one entry
	_ = binary.Write(&tiff, binary.BigEndian, []uint16{0x0112, 3, 0, 1, o, 0}) // tag, SHORT, count 1, value
	_ = binary.Write(&tiff, binary.BigEndian, uint32(0))                       // no next IFD
	seg := append([]byte("Exif\x00\x00"), tiff.Bytes()...)
	app1 := []byte{0xff, 0xe1, 0, 0}
	binary.BigEndian.PutUint16(app1[2:], uint16(len(seg)+2))
	out := append([]byte{0xff, 0xd8}, app1...)
	out = append(out, seg...)
	return append(out, b.Bytes()[2:]...)
}

// webp1x1 is a 1x1 lossless WebP.
var webp1x1, _ = base64.StdEncoding.DecodeString("UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA==")

func wavBytes() []byte {
	var b bytes.Buffer
	data := make([]byte, 800)
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, uint32(36+len(data)))
	b.WriteString("WAVEfmt ")
	_ = binary.Write(&b, binary.LittleEndian, []any{uint32(16), uint16(1), uint16(1), uint32(8000), uint32(8000), uint16(1), uint16(8)})
	b.WriteString("data")
	_ = binary.Write(&b, binary.LittleEndian, uint32(len(data)))
	b.Write(data)
	return b.Bytes()
}

// mp4Head is the start of an ISO BMFF file (an ftyp box); enough to sniff.
func mp4Head() []byte {
	b := []byte("\x00\x00\x00\x20ftypisom\x00\x00\x02\x00isomiso2avc1mp41")
	return append(b, make([]byte, 600)...)
}

// ---- harness ----------------------------------------------------------------

type env struct {
	srv   *testutil.Server
	owner *http.Client
	ownID string
	board string
}

func newEnv(t *testing.T, opts ...testutil.Option) *env {
	t.Helper()
	srv := testutil.NewServer(t, opts...)
	u := srv.CreateUser(t, "riley", auth.RoleUser)
	e := &env{srv: srv, owner: srv.SignIn(t, u.ID), ownID: u.ID}
	e.board = e.newBoard(t, u.ID)
	return e
}

func (e *env) newBoard(t *testing.T, owner string) string {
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

func (e *env) upload(t *testing.T, c *http.Client, board, name, ctype string, body []byte) (*http.Response, media.Info, string) {
	t.Helper()
	req := e.srv.Request(t, "POST", "/api/boards/"+board+"/media", bytes.NewReader(body))
	req.Header.Set("Content-Type", ctype)
	req.Header.Set(media.FilenameHeader, url.PathEscape(name))
	res, raw := testutil.Do(t, c, req)
	var in media.Info
	if res.StatusCode == http.StatusCreated {
		if err := json.Unmarshal([]byte(raw), &in); err != nil {
			t.Fatalf("upload answer %q: %v", raw, err)
		}
	}
	return res, in, raw
}

func (e *env) mustUpload(t *testing.T, name, ctype string, body []byte) media.Info {
	t.Helper()
	res, in, raw := e.upload(t, e.owner, e.board, name, ctype, body)
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("upload %s: %d %s", name, res.StatusCode, raw)
	}
	return in
}

func (e *env) get(t *testing.T, c *http.Client, path string, hdr ...string) (*http.Response, string) {
	t.Helper()
	req := e.srv.Request(t, "GET", path, nil)
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	return testutil.Do(t, c, req)
}

// ---- tests ------------------------------------------------------------------

func TestClassifyAndServe(t *testing.T) {
	e := newEnv(t)
	cases := []struct {
		name, ctype string
		body        []byte
		kind, mime  string
		w, h        int
		inline      bool
	}{
		{"cat.mp4", "video/mp4", pngBytes(t, 40, 20, false), "image", "image/png", 40, 20, true}, // a PNG renamed .mp4
		{"x.jpg", "image/jpeg", []byte("<!doctype html><html><script>alert(1)</script></html>"), "file", "text/html", 0, 0, false},
		{"evil.svg", "image/svg+xml", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), "file", "image/svg+xml", 0, 0, false},
		{"loop.gif", "image/gif", gifBytes(t, 64, 32, 3), "image", "image/gif", 64, 32, true},
		{"dot.webp", "application/octet-stream", webp1x1, "image", "image/webp", 1, 1, true},
		{"tone.wav", "audio/wav", wavBytes(), "audio", "audio/wav", 0, 0, true},
		{"clip.mp4", "video/mp4", mp4Head(), "video", "video/mp4", 0, 0, true},
		{"fake.png", "image/png", append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 100)...), "file", "application/octet-stream", 0, 0, false}, // magic, broken header
		{"notes.txt", "text/plain", []byte("hello there"), "file", "text/plain", 0, 0, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := e.mustUpload(t, c.name, c.ctype, c.body)
			if in.Kind != c.kind || in.Mime != c.mime || in.W != c.w || in.H != c.h || in.Name != c.name {
				t.Fatalf("got %+v, want kind %s mime %s %dx%d", in, c.kind, c.mime, c.w, c.h)
			}
			if in.URL != "/m/"+in.ID || (c.kind == "image") != (in.Thumb != "") {
				t.Fatalf("urls %+v", in)
			}
			res, body := e.get(t, e.owner, in.URL)
			if res.StatusCode != 200 || body != string(c.body) {
				t.Fatalf("GET: %d, %d bytes", res.StatusCode, len(body))
			}
			h := res.Header
			if !strings.HasPrefix(h.Get("Content-Security-Policy"), "sandbox;") || h.Get("X-Content-Type-Options") != "nosniff" {
				t.Errorf("isolation headers: %v", h)
			}
			disp := h.Get("Content-Disposition")
			if c.inline {
				if h.Get("Content-Type") != c.mime || !strings.HasPrefix(disp, "inline") {
					t.Errorf("inline: type %q disposition %q", h.Get("Content-Type"), disp)
				}
			} else if h.Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(disp, "attachment") {
				t.Errorf("attachment: type %q disposition %q", h.Get("Content-Type"), disp)
			}
			if h.Get("ETag") == "" || !strings.Contains(h.Get("Cache-Control"), "private") {
				t.Errorf("cache headers: %v", h)
			}
		})
	}
}

func decodeAny(t *testing.T, b string) image.Image {
	t.Helper()
	m, _, err := image.Decode(strings.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestThumbnails(t *testing.T) {
	e := newEnv(t)
	// A big opaque PNG gets a 512 px JPEG thumbnail.
	in := e.mustUpload(t, "wide.png", "image/png", pngBytes(t, 1200, 600, false))
	res, body := e.get(t, e.owner, in.Thumb)
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "image/jpeg" {
		t.Fatalf("thumb: %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
	if b := decodeAny(t, body).Bounds(); b.Dx() != 512 || b.Dy() != 256 {
		t.Fatalf("thumb size %v", b)
	}
	// Transparency keeps PNG.
	in = e.mustUpload(t, "alpha.png", "image/png", pngBytes(t, 900, 300, true))
	res, _ = e.get(t, e.owner, in.Thumb)
	if res.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("alpha thumb type %s", res.Header.Get("Content-Type"))
	}
	// A phone photo stored 800x400 with orientation 6 shows 400x800.
	in = e.mustUpload(t, "phone.jpg", "image/jpeg", jpegOriented(t, 800, 400, 6))
	if in.W != 400 || in.H != 800 {
		t.Fatalf("oriented size %dx%d", in.W, in.H)
	}
	_, body = e.get(t, e.owner, in.Thumb)
	if b := decodeAny(t, body).Bounds(); b.Dx() != 256 || b.Dy() != 512 {
		t.Fatalf("oriented thumb %v", b)
	}
	// A big animated GIF: the thumbnail is its first frame; the original stays animated.
	raw := gifBytes(t, 700, 100, 4)
	in = e.mustUpload(t, "anim.gif", "image/gif", raw)
	res, body = e.get(t, e.owner, in.Thumb)
	if res.Header.Get("Content-Type") == "image/gif" || decodeAny(t, body).Bounds().Dx() != 512 {
		t.Fatalf("gif thumb %s", res.Header.Get("Content-Type"))
	}
	_, orig := e.get(t, e.owner, in.URL)
	g, err := gif.DecodeAll(strings.NewReader(orig))
	if err != nil || len(g.Image) != 4 {
		t.Fatalf("original gif: %v, %d frames", err, len(g.Image))
	}
	// A small image has no thumbnail of its own: /thumb is the original.
	small := pngBytes(t, 100, 50, false)
	in = e.mustUpload(t, "small.png", "image/png", small)
	if _, body := e.get(t, e.owner, in.Thumb); body != string(small) {
		t.Fatal("small image thumb is not the original")
	}
	// Non-images have no thumbnail.
	in = e.mustUpload(t, "a.wav", "audio/wav", wavBytes())
	if res, _ := e.get(t, e.owner, "/m/"+in.ID+"/thumb"); res.StatusCode != 404 {
		t.Fatalf("audio thumb %d", res.StatusCode)
	}
}

func TestNameIsCleaned(t *testing.T) {
	e := newEnv(t)
	in := e.mustUpload(t, "../../etc/\"pass\x01wd\".txt", "text/plain", []byte("x"))
	if in.Name != "passwd.txt" {
		t.Fatalf("name %q", in.Name)
	}
	in = e.mustUpload(t, "café ☕.txt", "text/plain", []byte("y"))
	res, _ := e.get(t, e.owner, in.URL)
	if d := res.Header.Get("Content-Disposition"); !strings.Contains(d, "filename*=utf-8''caf%C3%A9") {
		t.Fatalf("disposition %q", d)
	}
}

func TestRange(t *testing.T) {
	e := newEnv(t)
	body := mp4Head()
	in := e.mustUpload(t, "clip.mp4", "video/mp4", body)
	res, got := e.get(t, e.owner, in.URL, "Range", "bytes=4-11")
	if res.StatusCode != http.StatusPartialContent || got != "ftypisom" || res.Header.Get("Content-Range") != "bytes 4-11/"+strconv.Itoa(len(body)) {
		t.Fatalf("range: %d %q %q", res.StatusCode, got, res.Header.Get("Content-Range"))
	}
	if res.Header.Get("Accept-Ranges") != "bytes" {
		t.Fatal("no Accept-Ranges")
	}
	etag := res.Header.Get("ETag")
	if res, _ := e.get(t, e.owner, in.URL, "If-None-Match", etag); res.StatusCode != http.StatusNotModified {
		t.Fatalf("If-None-Match: %d", res.StatusCode)
	}
}

func TestAccess(t *testing.T) {
	e := newEnv(t)
	in := e.mustUpload(t, "a.png", "image/png", pngBytes(t, 10, 10, false))
	anon := e.srv.Client()
	bob := e.srv.CreateUser(t, "bob", auth.RoleUser)
	bobC := e.srv.SignIn(t, bob.ID)

	for _, p := range []string{in.URL, in.Thumb} {
		if res, _ := e.get(t, e.owner, p); res.StatusCode != 200 {
			t.Errorf("owner %s: %d", p, res.StatusCode)
		}
		// No sign-in redirect for media: a plain 404 for anyone without access.
		if res, _ := e.get(t, anon, p); res.StatusCode != 404 {
			t.Errorf("anonymous %s: %d", p, res.StatusCode)
		}
		if res, _ := e.get(t, bobC, p); res.StatusCode != 404 {
			t.Errorf("non-member %s: %d", p, res.StatusCode)
		}
	}
	if res, _ := e.get(t, e.owner, "/m/aaaaaaaaaaaaaaaa"); res.StatusCode != 404 {
		t.Errorf("unknown id: %d", res.StatusCode)
	}
	if res, _ := e.get(t, e.owner, "/m/..%2Floom.db"); res.StatusCode != 404 {
		t.Errorf("bad id: %d", res.StatusCode)
	}
	if res, _, _ := e.upload(t, bobC, e.board, "x.txt", "text/plain", []byte("x")); res.StatusCode != 403 {
		t.Errorf("non-member upload: %d", res.StatusCode)
	}
	if res, _, _ := e.upload(t, anon, e.board, "x.txt", "text/plain", []byte("x")); res.StatusCode != 401 {
		t.Errorf("anonymous upload: %d", res.StatusCode)
	}
	if res, _, _ := e.upload(t, e.owner, "aaaaaaaaaaaaaaaa", "x.txt", "text/plain", []byte("x")); res.StatusCode != 404 {
		t.Errorf("unknown board upload: %d", res.StatusCode)
	}
	// CSRF: a cross-site POST is refused before anything is read.
	req := e.srv.Request(t, "POST", "/api/boards/"+e.board+"/media", strings.NewReader("x"))
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.Header.Set("Origin", "https://evil.example")
	if res, _ := testutil.Do(t, e.owner, req); res.StatusCode != 403 {
		t.Errorf("cross-site upload: %d", res.StatusCode)
	}
	// A multipart form is refused: the body must be the file.
	if res, _, _ := e.upload(t, e.owner, e.board, "x", "multipart/form-data; boundary=x", []byte("--x--")); res.StatusCode != 415 {
		t.Errorf("multipart: %d", res.StatusCode)
	}
	if res, _, _ := e.upload(t, e.owner, e.board, "x", "text/plain", nil); res.StatusCode != 400 {
		t.Errorf("empty: %d", res.StatusCode)
	}
}

func TestCaps(t *testing.T) {
	e := newEnv(t, testutil.Env("MAX_UPLOAD", "1KiB"), testutil.Env("MAX_BOARD_BYTES", "2KiB"))
	big := bytes.Repeat([]byte("a"), 1025)
	res, _, raw := e.upload(t, e.owner, e.board, "big.txt", "text/plain", big)
	if res.StatusCode != 413 || !strings.Contains(raw, "1 KiB") {
		t.Fatalf("over MAX_UPLOAD: %d %s", res.StatusCode, raw)
	}
	// Without Content-Length (chunked) the stream limit still holds.
	req := e.srv.Request(t, "POST", "/api/boards/"+e.board+"/media", io.MultiReader(bytes.NewReader(big)))
	req.ContentLength = -1
	if res, _ := testutil.Do(t, e.owner, req); res.StatusCode != 413 {
		t.Fatalf("chunked over MAX_UPLOAD: %d", res.StatusCode)
	}
	part := bytes.Repeat([]byte("b"), 900)
	e.mustUpload(t, "one.txt", "text/plain", part)
	e.mustUpload(t, "two.txt", "text/plain", append(part, 'c'))
	res, _, raw = e.upload(t, e.owner, e.board, "three.txt", "text/plain", append(part, 'd'))
	if res.StatusCode != 413 || !strings.Contains(raw, "full") {
		t.Fatalf("over MAX_BOARD_BYTES: %d %s", res.StatusCode, raw)
	}
	// Nothing of the refused uploads is left behind.
	if n := countFiles(t, filepath.Join(e.srv.App.Cfg.FilesDir, "media")); n != 2 {
		t.Fatalf("%d files under media/, want 2", n)
	}
}

func countFiles(t *testing.T, dir string) int {
	t.Helper()
	n := 0
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			n++
		}
		return nil
	})
	return n
}

func TestDedup(t *testing.T) {
	e := newEnv(t)
	body := pngBytes(t, 800, 400, false)
	a := e.mustUpload(t, "a.png", "image/png", body)
	b := e.mustUpload(t, "b.png", "image/png", body)
	other := e.newBoard(t, e.ownID)
	_, c, _ := e.upload(t, e.owner, other, "c.png", "image/png", body)
	if a.ID == b.ID || b.ID == c.ID || c.ID == "" {
		t.Fatalf("ids %s %s %s", a.ID, b.ID, c.ID)
	}
	if b.W != 800 || b.Name != "b.png" || c.Thumb == "" {
		t.Fatalf("dedup row %+v", b)
	}
	// One blob and one thumbnail on disk.
	if n := countFiles(t, filepath.Join(e.srv.App.Cfg.FilesDir, "media")); n != 2 {
		t.Fatalf("%d files, want blob + thumb", n)
	}
	// Concurrent uploads of the same bytes.
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := e.srv.Request(t, "POST", "/api/boards/"+e.board+"/media", bytes.NewReader(body))
			res, err := e.owner.Do(req)
			if err == nil {
				_ = res.Body.Close()
				if res.StatusCode != 201 {
					t.Errorf("concurrent upload %d", res.StatusCode)
				}
			}
		}()
	}
	wg.Wait()
	if n := countFiles(t, filepath.Join(e.srv.App.Cfg.FilesDir, "media")); n != 2 {
		t.Fatalf("%d files after concurrent uploads", n)
	}
}

func TestCopy(t *testing.T) {
	e := newEnv(t)
	in := e.mustUpload(t, "a.png", "image/png", pngBytes(t, 10, 10, false))
	mine := e.newBoard(t, e.ownID)
	bob := e.srv.CreateUser(t, "bob", auth.RoleUser)
	bobC := e.srv.SignIn(t, bob.ID)
	bobs := e.newBoard(t, bob.ID)

	cp := func(c *http.Client, id, to string) (*http.Response, string) {
		return testutil.Do(t, c, e.srv.Request(t, "POST", "/api/media/"+id+"/copy?to="+to, nil))
	}
	res, raw := cp(e.owner, in.ID, mine)
	if res.StatusCode != 201 {
		t.Fatalf("copy: %d %s", res.StatusCode, raw)
	}
	var out media.Info
	_ = json.Unmarshal([]byte(raw), &out)
	if out.ID == in.ID || out.Name != "a.png" || out.Kind != "image" {
		t.Fatalf("copy answer %+v", out)
	}
	if res, _ := e.get(t, e.owner, out.URL); res.StatusCode != 200 {
		t.Fatalf("copied media: %d", res.StatusCode)
	}
	if res, _ := cp(bobC, in.ID, bobs); res.StatusCode != 404 {
		t.Errorf("copy from a board bob can't see: %d", res.StatusCode)
	}
	if res, _ := cp(e.owner, in.ID, bobs); res.StatusCode != 403 {
		t.Errorf("copy to a board riley can't edit: %d", res.StatusCode)
	}
	if res, _ := cp(e.srv.Client(), in.ID, mine); res.StatusCode != 401 {
		t.Errorf("anonymous copy: %d", res.StatusCode)
	}
	if res, _ := cp(e.owner, in.ID, ""); res.StatusCode != 400 {
		t.Errorf("copy without to: %d", res.StatusCode)
	}
	if res, _ := cp(e.owner, "aaaaaaaaaaaaaaaa", mine); res.StatusCode != 404 {
		t.Errorf("copy unknown: %d", res.StatusCode)
	}
}

// ---- GC -------------------------------------------------------------------------

type fakeFlusher struct {
	mu     sync.Mutex
	boards []string
	fail   bool
	before func(board string) // runs inside Flush, e.g. to write doc_refs
}

func (f *fakeFlusher) Flush(_ context.Context, board string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.boards = append(f.boards, board)
	if f.before != nil {
		f.before(board)
	}
	if f.fail {
		return errors.New("sync down")
	}
	return nil
}

func TestGC(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	d := e.srv.App.DB
	exec := func(q string, args ...any) {
		t.Helper()
		if err := d.Tx(ctx, func(tx *sql.Tx) error { _, err := tx.ExecContext(ctx, q, args...); return err }); err != nil {
			t.Fatal(err)
		}
	}
	snapshot := func(board string, at time.Time, refs ...string) {
		t.Helper()
		exec(`UPDATE board_docs SET snapshot_at = ? WHERE board_id = ?`, db.Millis(at), board)
		exec(`DELETE FROM doc_refs WHERE board_id = ?`, board)
		for _, r := range refs {
			exec(`INSERT INTO doc_refs (board_id, kind, ref_id) VALUES (?, 'media', ?)`, board, r)
		}
	}
	state := func(id string) (exists bool, orphaned bool) {
		t.Helper()
		var o sql.NullInt64
		err := d.R.QueryRowContext(ctx, `SELECT orphaned_at FROM media WHERE id = ?`, id).Scan(&o)
		if errors.Is(err, sql.ErrNoRows) {
			return false, false
		}
		if err != nil {
			t.Fatal(err)
		}
		return true, o.Valid
	}

	shared := pngBytes(t, 700, 300, false)
	kept := e.mustUpload(t, "kept.png", "image/png", shared)
	gone := e.mustUpload(t, "gone.png", "image/png", pngBytes(t, 20, 20, false))
	twin := e.mustUpload(t, "twin.png", "image/png", shared) // same blob as kept

	t0 := time.Now()
	clock := t0
	fl := &fakeFlusher{}
	svc := media.New(media.Deps{DB: d, Log: slog.New(slog.DiscardHandler), FilesDir: e.srv.App.Cfg.FilesDir, Flusher: fl, Now: func() time.Time { return clock },
		MaxUpload: 1 << 30, MaxBoardBytes: 1 << 30})
	sweep := func(at time.Time) media.SweepStats {
		t.Helper()
		clock = at
		st, err := svc.Sweep(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return st
	}

	// No snapshot since the uploads: nothing can be judged yet.
	if st := sweep(t0.Add(time.Hour)); st.Orphaned != 0 {
		t.Fatalf("orphaned before any snapshot: %+v", st)
	}
	// A snapshot older than the uploads says nothing either.
	snapshot(e.board, t0.Add(-time.Minute))
	if st := sweep(t0.Add(time.Hour)); st.Orphaned != 0 {
		t.Fatalf("orphaned by an older snapshot: %+v", st)
	}
	// A newer snapshot references only kept.
	snapshot(e.board, t0.Add(time.Minute), kept.ID)
	if st := sweep(t0.Add(time.Hour)); st.Orphaned != 2 {
		t.Fatalf("orphaned: %+v", st)
	}
	if _, o := state(kept.ID); o {
		t.Fatal("kept is orphaned")
	}
	// Undo brings twin back before its grace is up: the mark clears.
	snapshot(e.board, t0.Add(2*time.Hour), kept.ID, twin.ID)
	if st := sweep(t0.Add(3 * time.Hour)); st.Revived != 1 {
		t.Fatalf("revived: %+v", st)
	}
	// And it goes again.
	snapshot(e.board, t0.Add(4*time.Hour), kept.ID)
	sweep(t0.Add(5 * time.Hour)) // twin orphaned at +5h, gone at +1h

	// Six days after gone was orphaned: still in its grace period.
	if st := sweep(t0.Add(6 * 24 * time.Hour)); st.Deleted != 0 {
		t.Fatalf("deleted inside the grace period: %+v", st)
	}
	// The sidecar is down: nothing is deleted without a fresh flush.
	fl.fail = true
	if st := sweep(t0.Add(7*24*time.Hour + 2*time.Hour)); st.Deleted != 0 {
		t.Fatalf("deleted without a flush: %+v", st)
	}
	fl.fail = false
	// Past 7 days: gone is deleted and its blob too; the flush came first.
	fl.boards = nil
	st := sweep(t0.Add(7*24*time.Hour + 2*time.Hour))
	if st.Deleted != 1 || st.Blobs != 1 || len(fl.boards) != 1 || fl.boards[0] != e.board {
		t.Fatalf("after grace: %+v, flushed %v", st, fl.boards)
	}
	if ok, _ := state(gone.ID); ok {
		t.Fatal("gone still has a row")
	}
	if res, _ := e.get(t, e.owner, gone.URL); res.StatusCode != 404 {
		t.Fatalf("deleted media still served: %d", res.StatusCode)
	}
	// twin's grace ends 7 days after +5h; the flush shows it is in use again
	// (a tab that had it open): it survives and is revived.
	fl.before = func(board string) {
		exec(`INSERT INTO doc_refs (board_id, kind, ref_id) VALUES (?, 'media', ?) ON CONFLICT DO NOTHING`, board, twin.ID)
	}
	if st := sweep(t0.Add(7*24*time.Hour + 6*time.Hour)); st.Deleted != 0 {
		t.Fatalf("deleted a row the flush showed in use: %+v", st)
	}
	if ok, o := state(twin.ID); !ok || o {
		t.Fatalf("twin: exists %v orphaned %v", ok, o)
	}
	// Now really orphaned: twin's row goes, but its blob stays for kept.
	fl.before = nil
	snapshot(e.board, t0.Add(8*24*time.Hour), kept.ID)
	sweep(t0.Add(8*24*time.Hour + time.Hour))
	st = sweep(t0.Add(15*24*time.Hour + 2*time.Hour))
	if st.Deleted != 1 || st.Blobs != 0 {
		t.Fatalf("twin delete: %+v", st)
	}
	if res, body := e.get(t, e.owner, kept.URL); res.StatusCode != 200 || body != string(shared) {
		t.Fatalf("kept after its twin went: %d", res.StatusCode)
	}

	// Min age: a row orphaned long enough but younger than 24 h stays.
	young := e.mustUpload(t, "young.png", "image/png", pngBytes(t, 30, 30, false))
	exec(`UPDATE media SET orphaned_at = ? WHERE id = ?`, db.Millis(time.Now().Add(-30*24*time.Hour)), young.ID)
	if st := sweep(time.Now().Add(time.Hour)); st.Deleted != 0 {
		t.Fatalf("deleted a row younger than MinAge: %+v", st)
	}
	if st := sweep(time.Now().Add(25 * time.Hour)); st.Deleted != 1 {
		t.Fatalf("young row after MinAge: %+v", st)
	}
}

func TestGCPeriodsConfigurable(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	in := e.mustUpload(t, "x.txt", "text/plain", []byte("x"))
	d := e.srv.App.DB
	if err := d.Tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE board_docs SET snapshot_at = ? WHERE board_id = ?`, db.Millis(time.Now().Add(time.Second)), e.board)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	clock := time.Now().Add(2 * time.Second)
	svc := media.New(media.Deps{DB: d, Log: slog.New(slog.DiscardHandler), FilesDir: e.srv.App.Cfg.FilesDir, Now: func() time.Time { return clock },
		OrphanGrace: time.Second, MinAge: time.Second, MaxUpload: 1, MaxBoardBytes: 1})
	if _, err := svc.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(2 * time.Second)
	st, err := svc.Sweep(ctx)
	if err != nil || st.Deleted != 1 {
		t.Fatalf("short periods: %+v %v", st, err)
	}
	if res, _ := e.get(t, e.owner, in.URL); res.StatusCode != 404 {
		t.Fatalf("still served: %d", res.StatusCode)
	}
}

// An extended (VP8X) WebP with the animation and ICC bits set: the kind of file
// phones and GIF converters write. x/image reads its canvas size but cannot
// decode animation, so it is an image with no thumbnail of its own.
func TestAnimatedWebP(t *testing.T) {
	e := newEnv(t)
	vp8x := []byte{0x02 | 0x20, 0, 0, 0, 0x1f, 0x03, 0x00, 0x57, 0x02, 0x00} // 800 x 600 (minus one, 24-bit LE)
	anim := []byte{0, 0, 0, 0, 0, 0}
	var b bytes.Buffer
	chunk := func(fcc string, data []byte) {
		b.WriteString(fcc)
		_ = binary.Write(&b, binary.LittleEndian, uint32(len(data)))
		b.Write(data)
		if len(data)%2 == 1 {
			b.WriteByte(0)
		}
	}
	chunk("VP8X", vp8x)
	chunk("ANIM", anim)
	body := append([]byte("RIFF"), make([]byte, 4)...)
	binary.LittleEndian.PutUint32(body[4:], uint32(4+b.Len()))
	body = append(append(body, "WEBP"...), b.Bytes()...)
	in := e.mustUpload(t, "loop.webp", "image/webp", body)
	if in.Kind != "image" || in.Mime != "image/webp" || in.W != 800 || in.H != 600 {
		t.Fatalf("animated webp: %+v", in)
	}
	res, got := e.get(t, e.owner, in.Thumb)
	if res.StatusCode != 200 || got != string(body) {
		t.Fatalf("thumb of an animated webp: %d", res.StatusCode)
	}
}
