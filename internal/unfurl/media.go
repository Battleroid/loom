package unfurl

import (
	"bytes"
	"encoding/binary"
	"image"
	_ "image/gif"  // DecodeConfig
	_ "image/jpeg" // DecodeConfig
	_ "image/png"  // DecodeConfig
	"net/http"
)

// sniffImage returns the type of an image loom will re-host, or "" for
// anything else (SVG and HTML included: they could carry script).
func sniffImage(b []byte, icon bool) string {
	switch ct := http.DetectContentType(b); ct {
	case "image/jpeg", "image/png", "image/gif", "image/webp":
		return ct
	case "image/x-icon", "image/vnd.microsoft.icon":
		if icon {
			return "image/x-icon"
		}
	}
	if isAVIF(b) {
		return "image/avif"
	}
	return ""
}

// sniffVideo accepts mp4 and webm only.
func sniffVideo(b []byte) string {
	switch ct := http.DetectContentType(b); ct {
	case "video/mp4", "video/webm":
		return ct
	}
	// DetectContentType only knows some mp4 brands; any ISO BMFF "ftyp"
	// with a video brand is mp4 to a browser.
	if len(b) >= 12 && string(b[4:8]) == "ftyp" {
		switch string(b[8:12]) {
		case "isom", "iso2", "iso5", "iso6", "mp41", "mp42", "avc1", "dash", "M4V ", "MSNV":
			return "video/mp4"
		}
	}
	return ""
}

func isAVIF(b []byte) bool {
	return len(b) >= 12 && string(b[4:8]) == "ftyp" && (string(b[8:12]) == "avif" || string(b[8:12]) == "avis")
}

// imageSize reads an image's dimensions from its header; 0, 0 if unknown.
func imageSize(b []byte, mime string) (int, int) {
	if mime == "image/webp" {
		return webpSize(b)
	}
	if mime == "image/avif" || mime == "image/x-icon" {
		return 0, 0
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return 0, 0
	}
	return cfg.Width, cfg.Height
}

// webpSize parses the VP8, VP8L and VP8X headers (the standard library has
// no WebP decoder).
func webpSize(b []byte) (int, int) {
	if len(b) < 30 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WEBP" {
		return 0, 0
	}
	chunk := string(b[12:16])
	d := b[20:]
	switch chunk {
	case "VP8 ":
		// Frame tag (3 bytes), start code 9d 01 2a, then 14-bit width and height.
		if len(d) < 10 || d[3] != 0x9d || d[4] != 0x01 || d[5] != 0x2a {
			return 0, 0
		}
		return int(binary.LittleEndian.Uint16(d[6:8]) & 0x3fff), int(binary.LittleEndian.Uint16(d[8:10]) & 0x3fff)
	case "VP8L":
		if len(d) < 5 || d[0] != 0x2f {
			return 0, 0
		}
		v := binary.LittleEndian.Uint32(d[1:5])
		return int(v&0x3fff) + 1, int((v>>14)&0x3fff) + 1
	case "VP8X":
		if len(d) < 10 {
			return 0, 0
		}
		w := int(d[4]) | int(d[5])<<8 | int(d[6])<<16
		h := int(d[7]) | int(d[8])<<8 | int(d[9])<<16
		return w + 1, h + 1
	}
	return 0, 0
}
