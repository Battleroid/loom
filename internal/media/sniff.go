package media

import (
	"bytes"
	"net/http"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Kinds of media. A node of the same type shows each one.
const (
	KindImage = "image"
	KindVideo = "video"
	KindAudio = "audio"
	KindFile  = "file"
)

// sniffLen is how much of the upload classify looks at.
const sniffLen = 512

// inline lists the only types /m/{id} serves inline. Each is what classify
// returns for bytes that start like that format; anything else is served as
// an attachment of type application/octet-stream.
var inline = map[string]string{
	"image/png":  KindImage,
	"image/jpeg": KindImage,
	"image/gif":  KindImage,
	"image/webp": KindImage,
	"video/mp4":  KindVideo,
	"video/webm": KindVideo,
	"audio/mpeg": KindAudio,
	"audio/aac":  KindAudio,
	"audio/mp4":  KindAudio,
	"audio/ogg":  KindAudio,
	"audio/wav":  KindAudio,
	"audio/flac": KindAudio,
}

// mp4Brands are ISO base media major brands browsers play as video/mp4.
var mp4Brands = map[string]bool{
	"isom": true, "iso2": true, "iso3": true, "iso4": true, "iso5": true, "iso6": true,
	"mp41": true, "mp42": true, "avc1": true, "M4V ": true, "M4VP": true, "dash": true, "mmp4": true, "MSNV": true,
}

// m4aBrands are the audio-only ones.
var m4aBrands = map[string]bool{"M4A ": true, "M4B ": true, "F4A ": true}

// classify decides what an upload is from its first bytes. The client's
// Content-Type and the file name's extension are never trusted: a PNG
// renamed .mp4 is an image, and HTML renamed .jpg is a file. SVG is always a
// file (it can carry script). Images are confirmed later by decoding their
// header (DecodeConfig); one that fails becomes a file.
func classify(head []byte, name string) (kind, mime string) {
	if m := magic(head); m != "" {
		return inline[m], m
	}
	// http.DetectContentType names the rest, for the file card only.
	m := http.DetectContentType(head)
	if i := strings.IndexByte(m, ';'); i >= 0 {
		m = m[:i]
	}
	if isSVG(head, name) {
		m = "image/svg+xml"
	}
	if _, ok := inline[m]; ok {
		// DetectContentType knows a format magic() did not accept (an
		// unusual mp4 brand, say). Not on the allowlist path: a file.
		m = "application/octet-stream"
	}
	return KindFile, m
}

// magic returns the inline type for head, or "".
func magic(b []byte) string {
	has := func(off int, sig string) bool { return len(b) >= off+len(sig) && string(b[off:off+len(sig)]) == sig }
	switch {
	case has(0, "\x89PNG\r\n\x1a\n"):
		return "image/png"
	case has(0, "\xff\xd8\xff"):
		return "image/jpeg"
	case has(0, "GIF87a"), has(0, "GIF89a"):
		return "image/gif"
	case has(0, "RIFF") && has(8, "WEBP"):
		return "image/webp"
	case has(0, "RIFF") && has(8, "WAVE"):
		return "audio/wav"
	case has(4, "ftyp") && len(b) >= 12:
		brand := string(b[8:12])
		if m4aBrands[brand] {
			return "audio/mp4"
		}
		if mp4Brands[brand] {
			return "video/mp4"
		}
	case has(0, "\x1a\x45\xdf\xa3"):
		// EBML: WebM declares its DocType in the header; Matroska (.mkv)
		// often does not play, so it is a file.
		if bytes.Contains(b[:min(len(b), 64)], []byte("webm")) {
			return "video/webm"
		}
	case has(0, "OggS"):
		if bytes.Contains(b, []byte("OpusHead")) || bytes.Contains(b, []byte("\x01vorbis")) || bytes.Contains(b, []byte("\x7fFLAC")) {
			return "audio/ogg"
		}
	case has(0, "fLaC"):
		return "audio/flac"
	case has(0, "ID3"):
		return "audio/mpeg"
	case len(b) >= 4 && b[0] == 0xff && b[1]&0xe0 == 0xe0:
		// An MPEG audio frame (or ADTS AAC) with a valid header.
		layer := (b[1] >> 1) & 3
		rate := b[2] >> 4
		if layer == 0 && b[1]&0xf6 == 0xf0 {
			return "audio/aac"
		}
		if layer != 0 && rate != 0xf && rate != 0 && (b[2]>>2)&3 != 3 {
			return "audio/mpeg"
		}
	}
	return ""
}

func isSVG(head []byte, name string) bool {
	if strings.EqualFold(path.Ext(name), ".svg") || strings.EqualFold(path.Ext(name), ".svgz") {
		return true
	}
	return bytes.Contains(bytes.ToLower(head), []byte("<svg"))
}

// cleanName makes an upload's name safe to store and to send back in a
// Content-Disposition header: the last path element, no control or
// reserved characters, no leading dots, at most 180 characters.
func cleanName(raw string) string {
	if i := strings.LastIndexAny(raw, `/\`); i >= 0 {
		raw = raw[i+1:]
	}
	if !utf8.ValidString(raw) {
		raw = strings.ToValidUTF8(raw, "")
	}
	var sb strings.Builder
	for _, r := range raw {
		switch {
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r), strings.ContainsRune(`"<>:|?*`, r):
			continue
		}
		sb.WriteRune(r)
	}
	s := strings.TrimLeft(strings.TrimSpace(sb.String()), ".")
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > 180 {
		ext := path.Ext(s)
		if len([]rune(ext)) > 12 {
			ext = ""
		}
		s = string(r[:180-len([]rune(ext))]) + ext
	}
	if s == "" {
		return "file"
	}
	return s
}
