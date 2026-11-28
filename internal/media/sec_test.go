package media_test

// HTTP regression tests for the security review's media findings (C1, C4).

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"net/http"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/media"
)

// C1: two scan bombs upload without tying up the decoders, and another
// user's upload meanwhile still gets its thumbnail promptly.
func TestSecC1BombUploadsStayCheap(t *testing.T) {
	e := newEnv(t)
	other := e.srv.CreateUser(t, "sam", auth.RoleUser)
	oc := e.srv.SignIn(t, other.ID)
	ob := e.newBoard(t, other.ID)
	bomb := media.ProgressiveBomb(6000, 6000, 1500)
	var wg sync.WaitGroup
	ids := make([]string, 2)
	for i := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b := append(append([]byte{}, bomb[:len(bomb)-2]...), 0xff, 0xfe, 0, 3, byte(i), 0xff, 0xd9) // unique bytes
			res, in, raw := e.upload(t, e.owner, e.board, "a.jpg", "image/jpeg", b)
			if res.StatusCode != http.StatusCreated || in.Kind != "image" {
				t.Errorf("bomb upload: %d %s", res.StatusCode, raw)
			}
			ids[i] = in.ID
		}()
	}
	t0 := time.Now()
	res, in, raw := e.upload(t, oc, ob, "cat.png", "image/png", pngBytes(t, 1200, 900, false))
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("victim upload: %d %s", res.StatusCode, raw)
	}
	wg.Wait()
	if d := time.Since(t0); d > 5*time.Second {
		t.Fatalf("uploads took %v with bombs in flight", d)
	}
	if r, _ := e.get(t, oc, in.Thumb); r.StatusCode != 200 || r.Header.Get("Content-Type") != "image/jpeg" {
		t.Fatalf("victim's thumbnail: %d %s", r.StatusCode, r.Header.Get("Content-Type"))
	}
	for _, id := range ids {
		var tm string
		_ = e.srv.App.DB.R.QueryRow(`SELECT thumb_mime FROM media WHERE id = ?`, id).Scan(&tm)
		if tm != "" {
			t.Fatalf("a bomb got a thumbnail (%s)", tm)
		}
		// And /thumb never serves the bomb itself in its place.
		if r, _ := e.get(t, e.owner, "/m/"+id+"/thumb"); r.StatusCode != http.StatusNotFound || r.Header.Get(media.NoThumbHeader) != "large" {
			t.Fatalf("a bomb's /thumb: %d %q", r.StatusCode, r.Header.Get(media.NoThumbHeader))
		}
	}
}

// C1: uploads are rate limited per user.
func TestSecC1UploadRateLimit(t *testing.T) {
	e := newEnv(t)
	limited := 0
	for i := 0; i < 130; i++ {
		res, _, _ := e.upload(t, e.owner, e.board, "n.txt", "text/plain", []byte("note "+strconv.Itoa(i)))
		if res.StatusCode == http.StatusTooManyRequests {
			limited++
			if res.Header.Get("Retry-After") == "" {
				t.Fatal("429 without Retry-After")
			}
		}
	}
	if limited == 0 {
		t.Fatal("130 uploads in a burst were all accepted")
	}
	// Another user is not affected.
	other := e.srv.CreateUser(t, "sam", auth.RoleUser)
	if res, _, raw := e.upload(t, e.srv.SignIn(t, other.ID), e.newBoard(t, other.ID), "n.txt", "text/plain", []byte("x")); res.StatusCode != http.StatusCreated {
		t.Fatalf("another user: %d %s", res.StatusCode, raw)
	}
}

// hugePNG is a valid PNG header for w x h with one empty IDAT: the server
// reads its size but can never decode it.
func hugePNG(w, h uint32) []byte {
	var b bytes.Buffer
	b.Write([]byte("\x89PNG\r\n\x1a\n"))
	chunk := func(typ string, data []byte) {
		_ = binary.Write(&b, binary.BigEndian, uint32(len(data)))
		b.WriteString(typ)
		b.Write(data)
		_ = binary.Write(&b, binary.BigEndian, crc32.ChecksumIEEE(append([]byte(typ), data...)))
	}
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], w)
	binary.BigEndian.PutUint32(ihdr[4:], h)
	ihdr[8], ihdr[9] = 8, 2 // 8-bit RGB
	chunk("IHDR", ihdr)
	chunk("IDAT", []byte{0x78, 0x9c, 0x03, 0x00, 0x00, 0x00, 0x00, 0x01})
	chunk("IEND", nil)
	return b.Bytes()
}

// C4: an image too large for a thumbnail is a 404 on /thumb (marked as
// such), never its original; the original still serves on /m/.
func TestSecC4LargeImageThumb(t *testing.T) {
	e := newEnv(t)
	in := e.mustUpload(t, "huge.png", "image/png", hugePNG(10000, 8000))
	if in.Kind != "image" || in.W != 10000 || in.H != 8000 {
		t.Fatalf("huge png: %+v", in)
	}
	res, body := e.get(t, e.owner, in.Thumb)
	if res.StatusCode != http.StatusNotFound || res.Header.Get(media.NoThumbHeader) != "large" {
		t.Fatalf("thumb of a 80 MP image: %d %q (%d bytes)", res.StatusCode, res.Header.Get(media.NoThumbHeader), len(body))
	}
	if res, _ := e.get(t, e.owner, in.URL); res.StatusCode != 200 {
		t.Fatalf("original: %d", res.StatusCode)
	}
	// A missing image's 404 carries no such mark.
	if res, _ := e.get(t, e.owner, "/m/aaaaaaaaaaaaaaaa/thumb"); res.StatusCode != 404 || res.Header.Get(media.NoThumbHeader) != "" {
		t.Fatalf("missing: %d %q", res.StatusCode, res.Header.Get(media.NoThumbHeader))
	}
}
