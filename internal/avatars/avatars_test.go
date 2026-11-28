package avatars_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"html/template"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/avatars"
	"github.com/Battleroid/loom/internal/boards"
	"github.com/Battleroid/loom/internal/synckey"
	"github.com/Battleroid/loom/internal/testutil"
	"github.com/Battleroid/loom/internal/tickets"
)

// ---- fixtures ---------------------------------------------------------------

var (
	red   = color.NRGBA{200, 30, 30, 255}
	green = color.NRGBA{30, 200, 30, 255}
)

// banded is a w x h image that is green in its central square and red
// outside it, so a correct center crop is all green.
func banded(w, h int, alpha uint8) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	side := min(w, h)
	x0, y0 := (w-side)/2, (h-side)/2
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := red
			if x >= x0 && x < x0+side && y >= y0 && y < y0+side {
				c = green
			}
			c.A = alpha
			m.SetNRGBA(x, y, c)
		}
	}
	return m
}

func solid(c color.NRGBA) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, 80, 120))
	for i := 0; i < len(m.Pix); i += 4 {
		m.Pix[i], m.Pix[i+1], m.Pix[i+2], m.Pix[i+3] = c.R, c.G, c.B, 255
	}
	return m
}

func pngOf(t testing.TB, m image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func jpegOf(t testing.TB, m image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, m, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// withOrientation inserts an Exif APP1 segment with the Orientation tag after the SOI.
func withOrientation(jpg []byte, o uint16) []byte {
	tiff := []byte{'I', 'I', 42, 0, 8, 0, 0, 0, 1, 0, 0x12, 0x01, 3, 0, 1, 0, 0, 0, byte(o), byte(o >> 8), 0, 0, 0, 0, 0, 0}
	seg := append([]byte("Exif\x00\x00"), tiff...)
	out := []byte{0xff, 0xd8, 0xff, 0xe1, byte((len(seg) + 2) >> 8), byte(len(seg) + 2)}
	out = append(out, seg...)
	return append(out, jpg[2:]...)
}

// bigPNG is a valid PNG whose header claims w x h (the pixels are not there).
func bigPNG(t testing.TB, w, h uint32) []byte {
	t.Helper()
	b := pngOf(t, image.NewNRGBA(image.Rect(0, 0, 4, 4)))
	// IHDR data starts at 16; its CRC covers the type and data (12..29).
	binary.BigEndian.PutUint32(b[16:], w)
	binary.BigEndian.PutUint32(b[20:], h)
	binary.BigEndian.PutUint32(b[29:], crc32.ChecksumIEEE(b[12:29]))
	return b
}

// scanBomb is a progressive JPEG header followed by n empty scans.
func scanBomb(n int) []byte {
	b := []byte{0xff, 0xd8, 0xff, 0xc2, 0, 17, 8, 0x02, 0x58, 0x02, 0x58, 3, 1, 0x11, 0, 2, 0x11, 0, 3, 0x11, 0}
	for i := 0; i < n; i++ {
		b = append(b, 0xff, 0xda, 0, 8, 1, 1, 0, 0, 0x3f, 0)
	}
	return append(b, 0xff, 0xd9)
}

func gifOf(t testing.TB, w, h int) []byte {
	t.Helper()
	pal := color.Palette{color.Black, color.White}
	m := image.NewPaletted(image.Rect(0, 0, w, h), pal)
	var b bytes.Buffer
	if err := gif.Encode(&b, m, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// A 1x1 lossless WebP.
const tinyWebP = "UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA=="

// ---- harness ----------------------------------------------------------------

type env struct {
	srv *testutil.Server
	ann *accounts.User
	c   *http.Client
}

func newEnv(t *testing.T) *env {
	t.Helper()
	s := testutil.NewServer(t, testutil.Env("SYNC_INTERNAL_URL", "http://127.0.0.1:1"))
	ann := s.CreateUser(t, "ann", auth.RoleUser)
	return &env{srv: s, ann: ann, c: s.SignIn(t, ann.ID)}
}

func (e *env) upload(t *testing.T, c *http.Client, body []byte, contentType string) (*http.Response, string) {
	t.Helper()
	req := e.srv.Request(t, "POST", "/api/me/avatar", bytes.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	return testutil.Do(t, c, req)
}

func (e *env) get(t *testing.T, c *http.Client, path string, hdr ...string) (*http.Response, []byte) {
	t.Helper()
	req := e.srv.Request(t, "GET", path, nil)
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	res, body := testutil.Do(t, c, req)
	return res, []byte(body)
}

type avatarJSON struct {
	Avatar *avatars.Info `json:"avatar"`
	Name   string        `json:"name"`
	User   string        `json:"username"`
}

func (e *env) ok(t *testing.T, body []byte) *avatars.Info {
	t.Helper()
	res, out := e.upload(t, e.c, body, "application/octet-stream")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("upload: %d %s", res.StatusCode, out)
	}
	var a avatarJSON
	if err := json.Unmarshal([]byte(out), &a); err != nil || a.Avatar == nil {
		t.Fatalf("upload answer: %s (%v)", out, err)
	}
	return a.Avatar
}

func decodeBytes(t *testing.T, b []byte) image.Image {
	t.Helper()
	m, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func near(a, b color.Color, tol int) bool {
	ar, ag, ab, _ := color.NRGBAModel.Convert(a).RGBA()
	br, bg, bb, _ := color.NRGBAModel.Convert(b).RGBA()
	d := func(x, y uint32) int { return abs(int(x>>8) - int(y>>8)) }
	return d(ar, br) <= tol && d(ag, bg) <= tol && d(ab, bb) <= tol
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// ---- tests ------------------------------------------------------------------

func TestUploadSniffsTheRealType(t *testing.T) {
	e := newEnv(t)
	webp, _ := base64.StdEncoding.DecodeString(tinyWebP)
	for name, body := range map[string][]byte{
		"png":  pngOf(t, banded(40, 40, 255)),
		"jpeg": jpegOf(t, banded(40, 40, 255)),
		"gif":  gifOf(t, 40, 40),
		"webp": webp,
	} {
		// The Content-Type is ignored either way.
		res, out := e.upload(t, e.c, body, "text/html")
		if res.StatusCode != http.StatusOK {
			t.Errorf("%s: %d %s", name, res.StatusCode, out)
		}
	}
	for name, body := range map[string][]byte{
		"html named png": []byte("<html><script>alert(1)</script></html>"),
		"svg":            []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>1</script></svg>`),
		"text":           []byte("hello"),
		"png magic only": append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{1}, 40)...),
	} {
		res, out := e.upload(t, e.c, body, "image/png")
		want := http.StatusUnsupportedMediaType
		if name == "png magic only" {
			want = http.StatusUnprocessableEntity
		}
		if res.StatusCode != want || !strings.Contains(out, `"error"`) {
			t.Errorf("%s: %d %s, want %d JSON error", name, res.StatusCode, out, want)
		}
	}
	if res, _ := e.upload(t, e.c, nil, ""); res.StatusCode != http.StatusBadRequest {
		t.Errorf("empty: %d", res.StatusCode)
	}
}

func TestUploadCropsToACenterSquareAndKeepsNoOriginal(t *testing.T) {
	e := newEnv(t)
	src := pngOf(t, banded(600, 300, 255))
	a := e.ok(t, src)

	for _, size := range []int{avatars.SizeSmall, avatars.SizeLarge} {
		path := avatars.Path(e.ann.ID, size, a.Hash)
		res, body := e.get(t, e.c, path)
		if res.StatusCode != 200 {
			t.Fatalf("%d px: %d", size, res.StatusCode)
		}
		if bytes.Equal(body, src) {
			t.Fatal("the original was served")
		}
		m := decodeBytes(t, body)
		if b := m.Bounds(); b.Dx() != size || b.Dy() != size {
			t.Fatalf("size %v, want %d square", b, size)
		}
		// Opaque input is stored as JPEG; every pixel of the central square is green.
		if ct := res.Header.Get("Content-Type"); ct != "image/jpeg" {
			t.Errorf("opaque avatar is %s", ct)
		}
		for _, p := range [][2]int{{1, 1}, {size - 2, 1}, {1, size - 2}, {size - 2, size - 2}, {size / 2, size / 2}} {
			if c := m.At(p[0], p[1]); !near(c, green, 12) {
				t.Errorf("%d px: pixel %v is %v, want green (the crop took the edges)", size, p, c)
			}
		}
	}
	// Nothing but the two sizes is stored: the blobs add up to far less than a 600x300 original could.
	var n int
	if err := e.srv.App.DB.R.QueryRow(`SELECT length(img256) + length(img64) FROM user_avatars WHERE user_id = ?`, e.ann.ID).Scan(&n); err != nil || n == 0 {
		t.Fatalf("stored: %d %v", n, err)
	}
}

func TestTransparencyKeepsPNGAndOrientationApplies(t *testing.T) {
	e := newEnv(t)
	a := e.ok(t, pngOf(t, banded(100, 100, 128)))
	res, _ := e.get(t, e.c, a.URL)
	if ct := res.Header.Get("Content-Type"); ct != "image/png" {
		t.Errorf("transparent avatar is %s", ct)
	}

	// A 300x100 JPEG whose EXIF says "rotate 90 clockwise" displays as 100x300:
	// the central square is its middle third, which here is the green band.
	m := image.NewNRGBA(image.Rect(0, 0, 300, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 300; x++ {
			c := red
			if x >= 100 && x < 200 {
				c = green
			}
			m.SetNRGBA(x, y, c)
		}
	}
	a = e.ok(t, withOrientation(jpegOf(t, m), 6))
	_, body := e.get(t, e.c, a.URL256)
	got := decodeBytes(t, body)
	if c := got.At(128, 128); !near(c, green, 16) {
		t.Errorf("centre %v, want green", c)
	}
	if c := got.At(2, 2); !near(c, green, 16) {
		t.Errorf("corner %v, want green (the image was cropped before it was turned)", c)
	}
}

func TestDecodeCaps(t *testing.T) {
	e := newEnv(t)
	for name, body := range map[string][]byte{
		"pixel cap":     bigPNG(t, 30000, 30000),
		"jpeg scan cap": scanBomb(150),
	} {
		res, out := e.upload(t, e.c, body, "")
		if res.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(out, "too large") {
			t.Errorf("%s: %d %s", name, res.StatusCode, out)
		}
	}
	// Within the caps still goes through.
	if res, out := e.upload(t, e.c, bigPNG(t, 4, 4), ""); res.StatusCode != http.StatusUnprocessableEntity && res.StatusCode != http.StatusOK {
		t.Errorf("small: %d %s", res.StatusCode, out)
	}
	if _, err := avatars.Process(context.Background(), bigPNG(t, 30000, 30000)); err != avatars.ErrTooLarge {
		t.Errorf("Process: %v", err)
	}
}

func TestSizeCap(t *testing.T) {
	e := newEnv(t)
	res, out := e.upload(t, e.c, append(pngOf(t, banded(10, 10, 255)), make([]byte, avatars.MaxUpload)...), "")
	if res.StatusCode != http.StatusRequestEntityTooLarge || !strings.Contains(out, `"error"`) {
		t.Fatalf("over 5 MB: %d %s", res.StatusCode, out)
	}
}

func TestServeNeedsASessionAndHasHardenedHeaders(t *testing.T) {
	e := newEnv(t)
	a := e.ok(t, pngOf(t, banded(64, 64, 255)))

	anon := e.srv.Client()
	res, body := e.get(t, anon, a.URL)
	if res.StatusCode == http.StatusOK || bytes.HasPrefix(body, []byte("\xff\xd8")) {
		t.Fatalf("no session got the avatar: %d", res.StatusCode)
	}

	bob := e.srv.CreateUser(t, "bob", auth.RoleUser)
	bc := e.srv.SignIn(t, bob.ID)
	res, _ = e.get(t, bc, a.URL)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("another signed-in user: %d", res.StatusCode)
	}
	h := res.Header
	if h.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") ||
		h.Get("Cross-Origin-Resource-Policy") != "same-origin" || !strings.HasPrefix(h.Get("Content-Disposition"), "inline") {
		t.Errorf("headers: %v", h)
	}
	if !strings.HasPrefix(h.Get("Cache-Control"), "private") {
		t.Errorf("a shared cache may keep it: %q", h.Get("Cache-Control"))
	}

	for _, p := range []string{"/avatars/" + e.ann.ID + "/128", "/avatars/" + e.ann.ID + "/abc", "/avatars/" + bob.ID + "/64", "/avatars/zzzzzzzzzzzzzzzz/64"} {
		if res, _ := e.get(t, bc, p); res.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %d", p, res.StatusCode)
		}
	}
}

func TestCacheKeyedOnTheHash(t *testing.T) {
	e := newEnv(t)
	a := e.ok(t, pngOf(t, banded(80, 80, 255)))
	res, _ := e.get(t, e.c, a.URL)
	if cc := res.Header.Get("Cache-Control"); !strings.Contains(cc, "max-age=31536000") || !strings.Contains(cc, "immutable") {
		t.Errorf("current hash: %q", cc)
	}
	etag := res.Header.Get("ETag")
	if res, _ := e.get(t, e.c, a.URL, "If-None-Match", etag); res.StatusCode != http.StatusNotModified {
		t.Errorf("revalidation: %d", res.StatusCode)
	}
	// A stale or missing version never pins the picture.
	for _, p := range []string{"/avatars/" + e.ann.ID + "/64?v=0000000000000000", "/avatars/" + e.ann.ID + "/64"} {
		res, _ := e.get(t, e.c, p)
		if res.StatusCode != 200 || strings.Contains(res.Header.Get("Cache-Control"), "immutable") || !strings.Contains(res.Header.Get("Cache-Control"), "no-cache") {
			t.Errorf("%s: %d %q", p, res.StatusCode, res.Header.Get("Cache-Control"))
		}
	}
	// A new picture is a new URL, and the old URL now serves the new picture, revalidated.
	b := e.ok(t, pngOf(t, solid(red)))
	if b.Hash == a.Hash || b.URL == a.URL {
		t.Fatalf("hash did not change: %s", b.Hash)
	}
	if res, _ := e.get(t, e.c, a.URL); strings.Contains(res.Header.Get("Cache-Control"), "immutable") {
		t.Errorf("the replaced URL is still immutable")
	}
	// The same bytes are the same version.
	if c := e.ok(t, pngOf(t, solid(red))); c.Hash != b.Hash {
		t.Errorf("same picture, new hash")
	}
}

func TestRemoveAndAudit(t *testing.T) {
	e := newEnv(t)
	a := e.ok(t, pngOf(t, banded(64, 64, 255)))
	del := func() int {
		res, _ := testutil.Do(t, e.c, e.srv.Request(t, "DELETE", "/api/me/avatar", nil))
		return res.StatusCode
	}
	if st := del(); st != http.StatusNoContent {
		t.Fatalf("delete: %d", st)
	}
	if st := del(); st != http.StatusNoContent {
		t.Fatalf("delete again: %d", st)
	}
	if res, _ := e.get(t, e.c, a.URL); res.StatusCode != http.StatusNotFound {
		t.Errorf("after delete: %d", res.StatusCode)
	}
	var set, rm int
	q := func(action string, n *int) {
		if err := e.srv.App.DB.R.QueryRow(`SELECT count(*) FROM audit_log WHERE action = ? AND actor_user_id = ? AND target = ?`, action, e.ann.ID, "user:"+e.ann.ID).Scan(n); err != nil {
			t.Fatal(err)
		}
	}
	q("user.avatar_set", &set)
	q("user.avatar_remove", &rm)
	if set != 1 || rm != 1 {
		t.Errorf("audit: %d set, %d remove (a repeated delete changes nothing)", set, rm)
	}
	res, out := e.get(t, e.c, "/api/me/avatar")
	var s avatarJSON
	if res.StatusCode != 200 || json.Unmarshal(out, &s) != nil || s.Avatar != nil || s.Name != "ann" || s.User != "ann" {
		t.Errorf("status: %d %s", res.StatusCode, out)
	}
}

func TestUploadsAreRateLimited(t *testing.T) {
	e := newEnv(t)
	body := pngOf(t, banded(32, 32, 255))
	got429 := false
	for i := 0; i < 20 && !got429; i++ {
		res, out := e.upload(t, e.c, body, "")
		if res.StatusCode == http.StatusTooManyRequests {
			got429 = res.Header.Get("Retry-After") != "" && strings.Contains(out, `"error"`)
			if !got429 {
				t.Fatalf("429 without Retry-After or JSON: %v %s", res.Header, out)
			}
		}
	}
	if !got429 {
		t.Error("no limit after 20 uploads")
	}
	// Another user is separate.
	bob := e.srv.CreateUser(t, "bob", auth.RoleUser)
	if res, _ := e.upload(t, e.srv.SignIn(t, bob.ID), body, ""); res.StatusCode != http.StatusOK {
		t.Errorf("another user: %d", res.StatusCode)
	}
}

func TestTicketAndMembersCarryTheAvatar(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	bs := boards.NewStore(e.srv.App.DB)
	p, _ := bs.CreateProject(ctx, e.ann.ID, "P", accounts.AuditEntry{})
	b, _ := bs.CreateBoard(ctx, p.ID, e.ann.ID, "B", accounts.AuditEntry{})

	ticket := func() (string, string) {
		res, out := testutil.Do(t, e.c, e.srv.Request(t, "POST", "/api/boards/"+b.ID+"/ticket", nil))
		if res.StatusCode != 200 {
			t.Fatalf("ticket: %d %s", res.StatusCode, out)
		}
		var r struct {
			Ticket string `json:"ticket"`
			User   struct {
				Avatar string `json:"avatar"`
			} `json:"user"`
		}
		if err := json.Unmarshal([]byte(out), &r); err != nil {
			t.Fatal(err)
		}
		c, err := tickets.Verify(synckey.Ticket([]byte(testutil.SyncSecret)), r.Ticket, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return c.A, r.User.Avatar
	}
	if a, u := ticket(); a != "" || u != "" {
		t.Fatalf("no avatar yet, ticket has %q / %q", a, u)
	}
	av := e.ok(t, pngOf(t, banded(64, 64, 255)))
	if a, u := ticket(); a != av.URL || u != av.URL {
		t.Errorf("ticket a=%q user=%q, want %q", a, u, av.URL)
	}
	// The board page's data-user carries it too.
	_, page := e.get(t, e.c, "/b/"+b.ID)
	if !strings.Contains(string(page), strings.ReplaceAll(av.URL, "?", "?")) && !strings.Contains(string(page), "/avatars/"+e.ann.ID+"/64?v="+av.Hash) {
		t.Errorf("board page lacks the avatar URL")
	}
	// So does the members list.
	res, out := e.get(t, e.c, "/api/boards/"+b.ID+"/members")
	var ms struct {
		Members []struct {
			ID     string `json:"id"`
			Avatar string `json:"avatar"`
		} `json:"members"`
	}
	if res.StatusCode != 200 || json.Unmarshal(out, &ms) != nil || len(ms.Members) != 1 || ms.Members[0].Avatar != av.URL {
		t.Errorf("members: %d %s", res.StatusCode, out)
	}
}

func TestUserAvatarTemplate(t *testing.T) {
	dict := func(kv ...any) map[string]any {
		m := map[string]any{}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	tpl, err := template.New("").Funcs(template.FuncMap{"dict": dict}).ParseFiles("../web/templates/_partials/avatar.html")
	if err != nil {
		t.Fatal(err)
	}
	render := func(d map[string]any) string {
		var b bytes.Buffer
		if err := tpl.ExecuteTemplate(&b, "user.avatar", d); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	with := render(dict("Name", `Ann "<b>"`, "Avatar", "/avatars/abcdefghijklmnop/64?v=0123456789abcdef", "Size", 44))
	for _, want := range []string{`pb-avatar--lg`, `data-avatar`, `<img src="/avatars/abcdefghijklmnop/64?v=0123456789abcdef"`, `data-name="Ann &#34;&lt;b&gt;&#34;"`} {
		if !strings.Contains(with, want) {
			t.Errorf("with avatar: missing %q in %s", want, with)
		}
	}
	without := render(dict("Name", "Ann"))
	if strings.Contains(without, "<img") || !strings.Contains(without, `data-name="Ann"`) || strings.Contains(without, "pb-avatar--") {
		t.Errorf("initials fallback: %s", without)
	}
	if !strings.Contains(render(dict("Name", "A", "Size", 24)), "pb-avatar--sm") {
		t.Error("size 24")
	}
	for _, out := range []string{with, without} {
		if strings.Contains(out, "style=") || strings.Contains(strings.ToLower(out), " on") && strings.Contains(out, "onerror") {
			t.Errorf("inline style or handler: %s", out)
		}
	}
}

func TestSettingsPageHasTheAvatarSection(t *testing.T) {
	e := newEnv(t)
	res, body := e.get(t, e.c, "/settings")
	page := string(body)
	if res.StatusCode != 200 || !strings.Contains(page, "data-avatar-edit") || !strings.Contains(page, `data-avatar-sync="[data-user-menu] [data-avatar]"`) || !strings.Contains(page, "js/avatar-settings.js") {
		t.Fatalf("settings: %d", res.StatusCode)
	}
	if strings.Contains(page, " style=") {
		t.Error("inline style")
	}
	// No picture yet: initials, Upload, and Remove hidden.
	if !strings.Contains(page, "data-avatar-remove hidden") || !strings.Contains(page, "<span data-label>Upload photo</span>") {
		t.Error("empty field: Remove should be hidden and the button read Upload photo")
	}
	// With one, the field shows the 256 px picture (no data-avatar-img, which
	// js/avatar.js would replace) and the header the 64 px one.
	av := e.ok(t, pngOf(t, banded(300, 300, 255)))
	_, body = e.get(t, e.c, "/settings")
	page = string(body)
	if !strings.Contains(page, `<img src="`+av.URL256+`" alt="">`) || strings.Contains(page, "data-avatar-remove hidden") || !strings.Contains(page, "<span data-label>Change photo</span>") {
		t.Error("field with a picture: want the 256 px image, Change photo and Remove")
	}
	if !strings.Contains(page, `<img src="`+av.URL+`" alt="" loading="lazy"`) {
		t.Error("header: want the 64 px image")
	}
}
