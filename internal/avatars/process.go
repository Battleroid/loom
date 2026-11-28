package avatars

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/jpeg"
	"image/png"

	"golang.org/x/image/draw"

	"github.com/Battleroid/loom/internal/media"
)

// The two stored sizes, in pixels. Everything in the UI is 24-44 px, so 64
// covers it at 2x; 256 is the settings preview and the largest anyone gets.
const (
	SizeSmall = 64
	SizeLarge = 256
)

// MaxUpload is the most an avatar upload may be.
const MaxUpload = 5 << 20

// Errors from Process; handlers turn them into sentences.
var (
	// ErrType: not a PNG, JPEG, WebP or GIF by its bytes.
	ErrType = errors.New("avatars: not a supported image")
	// ErrTooLarge: past media's pixel, memory or JPEG-scan caps.
	ErrTooLarge = errors.New("avatars: image is too large to process")
	// ErrUnreadable: the header matched but the image would not decode.
	ErrUnreadable = errors.New("avatars: image could not be read")
)

// Result is what an upload becomes.
type Result struct {
	Mime   string // image/png (has transparency) or image/jpeg
	Img256 []byte
	Img64  []byte
	Hash   string
}

// Process sniffs data (the real type, never a header), decodes it under the
// caps uploads are thumbnailed with, crops the displayed image to its
// central square and encodes it at 256 and 64 px. The original is never kept.
func Process(ctx context.Context, data []byte) (Result, error) {
	mime := media.SniffImage(data)
	if mime == "" {
		return Result{}, ErrType
	}
	src, err := media.DecodeCapped(ctx, data, mime)
	switch {
	case errors.Is(err, media.ErrImageTooCostly):
		return Result{}, ErrTooLarge
	case err != nil:
		if ctx.Err() != nil {
			return Result{}, ctx.Err()
		}
		return Result{}, ErrUnreadable
	}
	big := Crop(src, SizeLarge)
	small := Crop(src, SizeSmall)
	var r Result
	r.Mime = "image/jpeg"
	if !opaque(big) {
		r.Mime = "image/png"
	}
	if r.Img256, err = encode(big, r.Mime); err != nil {
		return Result{}, err
	}
	if r.Img64, err = encode(small, r.Mime); err != nil {
		return Result{}, err
	}
	sum := sha256.Sum256(r.Img256)
	r.Hash = hex.EncodeToString(sum[:8])
	return r, nil
}

// Crop returns the central square of src scaled to size x size.
func Crop(src image.Image, size int) *image.RGBA {
	b := src.Bounds()
	side := min(b.Dx(), b.Dy())
	x0 := b.Min.X + (b.Dx()-side)/2
	y0 := b.Min.Y + (b.Dy()-side)/2
	dst := image.NewRGBA(image.Rect(0, 0, size, size))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, image.Rect(x0, y0, x0+side, y0+side), draw.Src, nil)
	return dst
}

func opaque(m *image.RGBA) bool {
	for i := 3; i < len(m.Pix); i += 4 {
		if m.Pix[i] != 0xff {
			return false
		}
	}
	return true
}

func encode(m *image.RGBA, mime string) ([]byte, error) {
	var buf bytes.Buffer
	var err error
	if mime == "image/png" {
		err = png.Encode(&buf, m)
	} else {
		err = jpeg.Encode(&buf, m, &jpeg.Options{Quality: 88})
	}
	return buf.Bytes(), err
}
