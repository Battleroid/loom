package media

// Internal tests for the security review's media findings (C1).

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// ProgressiveBomb is exported to the HTTP tests in media_test.
var ProgressiveBomb = progressiveBomb

type bitw struct {
	out  bytes.Buffer
	acc  uint32
	nacc uint
}

func (b *bitw) put(v uint32, n uint) {
	for i := int(n) - 1; i >= 0; i-- {
		b.acc = b.acc<<1 | (v>>uint(i))&1
		b.nacc++
		if b.nacc == 8 {
			by := byte(b.acc)
			b.out.WriteByte(by)
			if by == 0xff {
				b.out.WriteByte(0)
			}
			b.acc, b.nacc = 0, 0
		}
	}
}
func (b *bitw) flush() {
	for b.nacc != 0 {
		b.put(1, 1)
	}
}

func seg(buf *bytes.Buffer, marker byte, body []byte) {
	buf.Write([]byte{0xff, marker, byte((len(body) + 2) >> 8), byte(len(body) + 2)})
	buf.Write(body)
}

// progressiveBomb: a grayscale W x H progressive JPEG with nScans AC scans,
// each one a handful of EOB-run codes covering every block.
func progressiveBomb(w, h, nScans int) []byte {
	var buf bytes.Buffer
	buf.Write([]byte{0xff, 0xd8})
	dqt := make([]byte, 65)
	for i := 1; i < 65; i++ {
		dqt[i] = 1
	}
	seg(&buf, 0xdb, dqt)
	seg(&buf, 0xc2, []byte{8, byte(h >> 8), byte(h), byte(w >> 8), byte(w), 1, 1, 0x11, 0})
	counts := make([]byte, 16)
	counts[0] = 1
	dht := []byte{0x00}
	dht = append(dht, counts...)
	dht = append(dht, 0x00)
	dht = append(dht, 0x10)
	dht = append(dht, counts...)
	dht = append(dht, 0xe0)
	seg(&buf, 0xc4, dht)
	blocks := ((w + 7) / 8) * ((h + 7) / 8)
	// DC first scan: category 0 for every block.
	seg(&buf, 0xda, []byte{1, 1, 0x00, 0, 0, 0})
	var dc bitw
	for i := 0; i < blocks; i++ {
		dc.put(0, 1)
	}
	dc.flush()
	buf.Write(dc.out.Bytes())
	// AC scans.
	var ac bitw
	for left := blocks; left > 0; left -= 32767 {
		ac.put(0, 1)            // the one code: 0xE0, EOBRUN with 14 extra bits
		ac.put(32767-16384, 14) // run = 16384 + 16383
	}
	ac.flush()
	acData := ac.out.Bytes()
	for i := 0; i < nScans; i++ {
		seg(&buf, 0xda, []byte{1, 1, 0x00, 1, 63, 0})
		buf.Write(acData)
	}
	buf.Write([]byte{0xff, 0xd9})
	return buf.Bytes()
}

func baselineJPEG(t testing.TB, w, h int) []byte {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			m.Set(x, y, color.RGBA{uint8(x), uint8(y), uint8(x + y), 255})
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, m, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func cost(t *testing.T, b []byte) (int, error) {
	scans, _, _, err := jpegCostReader(bufio.NewReader(bytes.NewReader(b)))
	return scans, err
}

// C1: the marker walk refuses scan bombs and passes ordinary JPEGs.
func TestSecC1JPEGScanBomb(t *testing.T) {
	if n, err := cost(t, baselineJPEG(t, 900, 700)); n != 1 || err != nil {
		t.Fatalf("baseline: %d scans, %v", n, err)
	}
	// A plausible progressive file: a DC scan and five AC bands.
	if n, err := cost(t, progressiveBomb(2000, 1500, 5)); n != 6 || err != nil {
		t.Fatalf("modest progressive: %d scans, %v", n, err)
	}
	// Too many scans, and too much work in fewer scans than the cap.
	for _, scans := range []int{150, 40} {
		if _, err := cost(t, progressiveBomb(6000, 6000, scans)); !errors.Is(err, errJPEGCost) {
			t.Fatalf("%d-scan bomb: %v", scans, err)
		}
	}
	// Stuffed bytes and restart markers inside a scan are not markers.
	b := progressiveBomb(64, 64, 2)
	i := bytes.LastIndex(b, []byte{0xff, 0xd9})
	withRST := append(append(append([]byte{}, b[:i]...), 0xff, 0x00, 0xff, 0xd0, 0x12), b[i:]...)
	if n, err := cost(t, withRST); n != 3 || err != nil {
		t.Fatalf("stuffing/restart: %d scans, %v", n, err)
	}

	// End to end: the bomb is stored without a thumbnail, quickly.
	s := New(Deps{Log: slog.New(slog.DiscardHandler), FilesDir: t.TempDir()})
	f := filepath.Join(t.TempDir(), "bomb.jpg")
	bomb := progressiveBomb(6000, 6000, 1500)
	if err := os.WriteFile(f, bomb, 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := probeImage(f, "image/jpeg")
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	if s.worthDecoding(context.Background(), f, "image/jpeg", info) {
		t.Fatal("a 1500-scan bomb must not be decoded")
	}
	if d := time.Since(t0); d > 2*time.Second {
		t.Fatalf("the walk took %v", d)
	}
}

// C1: waiting for a decode slot ends with the request, and a decode past
// its budget is dropped while its goroutine keeps the slot until it ends.
func TestSecC1ThumbSemaphoreAndBudget(t *testing.T) {
	dir := t.TempDir()
	s := New(Deps{Log: slog.New(slog.DiscardHandler), FilesDir: dir, ThumbBudget: time.Millisecond})
	f := filepath.Join(dir, "big.jpg")
	if err := os.WriteFile(f, baselineJPEG(t, 3000, 2000), 0o600); err != nil {
		t.Fatal(err)
	}
	info, _ := probeImage(f, "image/jpeg")

	// Every slot taken: a cancelled request gives up at once.
	for range cap(s.thumbs) {
		s.thumbs <- struct{}{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	t0 := time.Now()
	_, _, err := s.thumbnail(ctx, f, "image/jpeg", info)
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(t0) > time.Second {
		t.Fatalf("blocked acquire: %v after %v", err, time.Since(t0))
	}
	for range cap(s.thumbs) {
		<-s.thumbs
	}

	// A 1 ms budget: no thumbnail, no file left behind, the slot comes back.
	dst, typ, err := s.thumbnail(context.Background(), f, "image/jpeg", info)
	if !errors.Is(err, errThumbTime) || dst != "" || typ != "" {
		t.Fatalf("over budget: %q %q %v", dst, typ, err)
	}
	gone := func() bool { _, err := os.Stat(f + ".thumb"); return errors.Is(err, os.ErrNotExist) }
	deadline := time.Now().Add(10 * time.Second)
	for (len(s.thumbs) > 0 || !gone()) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if len(s.thumbs) != 0 {
		t.Fatal("the abandoned decode never gave its slot back")
	}
	if !gone() {
		t.Fatal("abandoned thumbnail left behind")
	}
}
