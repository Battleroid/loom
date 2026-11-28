package media

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"image"
	"image/draw"
)

// ErrImageTooCostly means an image is past the decode caps: more pixels or
// decoded bytes than maxPixels and maxDecodeBytes allow, or a JPEG whose scan
// markers promise more work than maxJPEGScans and maxJPEGPasses allow.
var ErrImageTooCostly = errors.New("media: image is too large to decode")

// SniffImage names the image type of data from its first bytes: image/png,
// image/jpeg, image/gif or image/webp, or "" for anything else. Like classify
// it never trusts a header or a file name.
func SniffImage(data []byte) string {
	switch m := magic(data[:min(len(data), sniffLen)]); m {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return m
	}
	return ""
}

// DecodeCapped decodes data, an image of type mime (from SniffImage), under
// the same caps uploads are thumbnailed with, and returns it as displayed:
// the EXIF orientation applied, and for a GIF its first frame. It checks the
// header and, for a JPEG, the scan markers before it decodes a pixel, and
// stops reading when ctx ends. It returns ErrImageTooCostly past the caps.
//
// Callers outside this package (the avatar upload) share it so one set of
// limits guards every place the server decodes a stranger's image.
func DecodeCapped(ctx context.Context, data []byte, mime string) (image.Image, error) {
	cfg, err := decodeConfig(bytes.NewReader(data), mime)
	if err != nil {
		return nil, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, errors.New("media: empty image")
	}
	info := imageInfo{W: cfg.Width, H: cfg.Height, orient: 1, bpp: bytesPerPixel(cfg.ColorModel)}
	if mime == "image/jpeg" {
		info.orient = exifOrientation(data[:min(len(data), 128<<10)])
	}
	if !decodable(info) {
		return nil, ErrImageTooCostly
	}
	if mime == "image/jpeg" {
		if _, _, _, err := jpegCostReader(bufio.NewReader(bytes.NewReader(data))); errors.Is(err, errJPEGCost) {
			return nil, ErrImageTooCostly
		}
	}
	src, err := decode(ctxReader{ctx: ctx, r: bytes.NewReader(data)}, mime)
	if err != nil {
		return nil, err
	}
	if info.orient <= 1 {
		return src, nil
	}
	b := src.Bounds()
	rgba := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(rgba, rgba.Bounds(), src, b.Min, draw.Src)
	return orient(rgba, info.orient), nil
}
