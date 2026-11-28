package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"os"

	"golang.org/x/image/draw"
	"golang.org/x/image/webp"
)

// Thumbnails fit in a ThumbSize box. Images no larger than that get none;
// /m/{id}/thumb then serves the original. A larger image without one (too
// big or too costly to decode, or its decode failed) gets a 404 there.
const ThumbSize = 512

// maxPixels and maxDecodeBytes cap what the server decodes for a thumbnail:
// 40 MP, and about 160 MB for the decoded pixels (a 16-bit PNG takes 8 bytes
// a pixel, so it gets half the pixels). Bigger images are still images,
// with no thumbnail.
const (
	maxPixels      = 40_000_000
	maxDecodeBytes = 160_000_000
)

// imageInfo is what probeImage read from an image's header.
type imageInfo struct {
	W, H   int // as displayed: after EXIF orientation
	orient int // EXIF orientation 1-8 (JPEG only; 1 otherwise)
	bpp    int // bytes a decoded pixel takes
}

// bytesPerPixel is what the decoder allocates per pixel for model.
func bytesPerPixel(m color.Model) int {
	switch m {
	case color.RGBA64Model, color.NRGBA64Model:
		return 8
	case color.Gray16Model:
		return 2
	case color.GrayModel, color.AlphaModel:
		return 1
	case color.YCbCrModel:
		return 3 // 4:4:4 at most
	}
	if _, ok := m.(color.Palette); ok {
		return 1
	}
	return 4
}

func decodeConfig(r io.Reader, mime string) (image.Config, error) {
	switch mime {
	case "image/png":
		return png.DecodeConfig(r)
	case "image/jpeg":
		return jpeg.DecodeConfig(r)
	case "image/gif":
		return gif.DecodeConfig(r)
	case "image/webp":
		return webp.DecodeConfig(r)
	}
	return image.Config{}, errors.New("media: not an image type")
}

// decode reads the whole image; for a GIF that is its first frame.
func decode(r io.Reader, mime string) (image.Image, error) {
	switch mime {
	case "image/png":
		return png.Decode(r)
	case "image/jpeg":
		return jpeg.Decode(r)
	case "image/gif":
		return gif.Decode(r)
	case "image/webp":
		return webp.Decode(r)
	}
	return nil, errors.New("media: not an image type")
}

// probeImage checks that the file really is an image of type mime and reads
// its displayed size. An error means it is not (classify's magic matched but
// the header is broken), and the upload becomes a file.
func probeImage(file, mime string) (imageInfo, error) {
	f, err := os.Open(file) // #nosec G304 -- our own temp file
	if err != nil {
		return imageInfo{}, err
	}
	defer func() { _ = f.Close() }()
	cfg, err := decodeConfig(f, mime)
	if err != nil {
		return imageInfo{}, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return imageInfo{}, errors.New("media: empty image")
	}
	info := imageInfo{W: cfg.Width, H: cfg.Height, orient: 1, bpp: bytesPerPixel(cfg.ColorModel)}
	if mime == "image/jpeg" {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return imageInfo{}, err
		}
		head := make([]byte, 128<<10)
		n, _ := io.ReadFull(f, head)
		info.orient = exifOrientation(head[:n])
		if info.orient >= 5 {
			info.W, info.H = info.H, info.W
		}
	}
	return info, nil
}

// needsThumb reports whether an image this size is too large to be its own
// thumbnail.
func needsThumb(info imageInfo) bool {
	return max(info.W, info.H) > ThumbSize
}

// decodable reports whether a thumbnail of an image this size may be made.
func decodable(info imageInfo) bool {
	px := int64(info.W) * int64(info.H)
	return px <= maxPixels && px*int64(max(info.bpp, 1)) <= maxDecodeBytes
}

// makeThumb writes a thumbnail of file (an image of type mime) to dst and
// returns its type: PNG when the image has transparency, else JPEG. It uses
// CatmullRom resampling and applies the EXIF orientation.
func makeThumb(ctx context.Context, file, mime string, info imageInfo, dst string) (string, error) {
	f, err := os.Open(file) // #nosec G304 -- our own temp file
	if err != nil {
		return "", err
	}
	// The decoders read as they go, so a deadline stops a slow decode at
	// its next read.
	src, err := decode(ctxReader{ctx: ctx, r: f}, mime)
	_ = f.Close()
	if err != nil {
		return "", err
	}
	// Scale in the stored orientation, then turn the small result.
	sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
	tw, th := fit(sw, sh, ThumbSize) // the box is square, so the fit still holds after a quarter turn
	scaled := image.NewRGBA(image.Rect(0, 0, tw, th))
	draw.CatmullRom.Scale(scaled, scaled.Bounds(), src, src.Bounds(), draw.Src, nil)
	out := orient(scaled, info.orient)

	var buf bytes.Buffer
	typ := "image/jpeg"
	if !opaque(src) {
		typ = "image/png"
		err = (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&buf, out)
	} else {
		err = jpeg.Encode(&buf, out, &jpeg.Options{Quality: 82})
	}
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(dst, buf.Bytes(), 0o640); err != nil {
		return "", err
	}
	return typ, nil
}

// fit scales w x h to fit a box x box square, keeping the aspect ratio.
func fit(w, h, box int) (int, int) {
	if w >= h {
		return box, max(1, (h*box+w/2)/w)
	}
	return max(1, (w*box+h/2)/h), box
}

func opaque(m image.Image) bool {
	if o, ok := m.(interface{ Opaque() bool }); ok {
		return o.Opaque()
	}
	return false
}

// orient applies EXIF orientation o (2-8) to m.
func orient(m *image.RGBA, o int) *image.RGBA {
	if o <= 1 || o > 8 {
		return m
	}
	w, h := m.Bounds().Dx(), m.Bounds().Dy()
	dw, dh := w, h
	if o >= 5 {
		dw, dh = h, w
	}
	out := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var dx, dy int
			switch o {
			case 2: // mirror horizontally
				dx, dy = w-1-x, y
			case 3: // rotate 180
				dx, dy = w-1-x, h-1-y
			case 4: // mirror vertically
				dx, dy = x, h-1-y
			case 5: // transpose
				dx, dy = y, x
			case 6: // rotate 90 clockwise
				dx, dy = h-1-y, x
			case 7: // transverse
				dx, dy = h-1-y, w-1-x
			case 8: // rotate 90 counter-clockwise
				dx, dy = y, w-1-x
			}
			i := m.PixOffset(x, y)
			j := out.PixOffset(dx, dy)
			copy(out.Pix[j:j+4], m.Pix[i:i+4])
		}
	}
	return out
}

// exifOrientation finds the Orientation tag (0x0112) in a JPEG's APP1 Exif
// segment. It returns 1 when there is none or the data is malformed.
func exifOrientation(b []byte) int {
	if len(b) < 4 || b[0] != 0xff || b[1] != 0xd8 {
		return 1
	}
	i := 2
	for i+4 <= len(b) {
		if b[i] != 0xff {
			return 1
		}
		marker := b[i+1]
		if marker == 0xff { // fill byte
			i++
			continue
		}
		if marker == 0xda || marker == 0xd9 { // start of scan / end of image
			return 1
		}
		n := int(binary.BigEndian.Uint16(b[i+2:]))
		if n < 2 || i+2+n > len(b) {
			return 1
		}
		seg := b[i+4 : i+2+n]
		if marker == 0xe1 && len(seg) > 14 && string(seg[:6]) == "Exif\x00\x00" {
			return tiffOrientation(seg[6:])
		}
		i += 2 + n
	}
	return 1
}

func tiffOrientation(t []byte) int {
	if len(t) < 8 {
		return 1
	}
	var bo binary.ByteOrder
	switch string(t[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return 1
	}
	if bo.Uint16(t[2:]) != 42 {
		return 1
	}
	off := int(bo.Uint32(t[4:]))
	if off < 8 || off+2 > len(t) {
		return 1
	}
	count := int(bo.Uint16(t[off:]))
	for k := 0; k < count; k++ {
		e := off + 2 + 12*k
		if e+12 > len(t) {
			return 1
		}
		if bo.Uint16(t[e:]) == 0x0112 && bo.Uint16(t[e+2:]) == 3 { // SHORT
			v := int(bo.Uint16(t[e+8:]))
			if v >= 1 && v <= 8 {
				return v
			}
			return 1
		}
	}
	return 1
}

// ctxReader fails its reads once ctx is done.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
