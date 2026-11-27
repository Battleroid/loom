package media

import (
	"strings"
	"testing"
)

func TestClassifyHeads(t *testing.T) {
	pad := func(s string) []byte { return append([]byte(s), make([]byte, 64)...) }
	cases := []struct {
		name string
		head []byte
		kind string
		mime string
	}{
		{"a.webm", pad("\x1a\x45\xdf\xa3\x9f\x42\x86\x81\x01\x42\xf7\x81\x01\x42\xf2\x81\x04\x42\xf3\x81\x08\x42\x82\x84webm"), KindVideo, "video/webm"},
		{"a.mkv", pad("\x1a\x45\xdf\xa3\x9f\x42\x86\x81\x01\x42\x82\x88matroska"), KindFile, "application/octet-stream"},
		{"a.m4a", pad("\x00\x00\x00\x20ftypM4A \x00\x00\x00\x00"), KindAudio, "audio/mp4"},
		{"a.mov", pad("\x00\x00\x00\x14ftypqt  \x00\x00\x00\x00"), KindFile, "application/octet-stream"},
		{"a.heic", pad("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00"), KindFile, "application/octet-stream"},
		{"a.opus", pad("OggS\x00\x02\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x01\x13OpusHead"), KindAudio, "audio/ogg"},
		{"a.ogv", pad("OggS\x00\x02\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x01\x2a\x80theora"), KindFile, "application/ogg"},
		{"a.flac", pad("fLaC\x00\x00\x00\x22"), KindAudio, "audio/flac"},
		{"a.mp3", pad("ID3\x04\x00\x00\x00\x00\x00\x00"), KindAudio, "audio/mpeg"},
		{"b.mp3", pad("\xff\xfb\x90\x64\x00"), KindAudio, "audio/mpeg"},
		{"a.aac", pad("\xff\xf1\x50\x80\x00"), KindAudio, "audio/aac"},
		{"a.bmp", pad("BM\x00\x00\x00\x00"), KindFile, "image/bmp"},
		{"a.pdf", pad("%PDF-1.7\n"), KindFile, "application/pdf"},
		{"x.jpg", pad("<html><body>"), KindFile, "text/html"},
		{"x.png", pad(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg">`), KindFile, "image/svg+xml"},
		{"data.bin", pad("\x00\x01\x02"), KindFile, "application/octet-stream"},
	}
	for _, c := range cases {
		kind, mime := classify(c.head, c.name)
		if kind != c.kind || mime != c.mime {
			t.Errorf("%s: %s %s, want %s %s", c.name, kind, mime, c.kind, c.mime)
		}
		if kind == KindFile {
			if _, ok := inline[mime]; ok {
				t.Errorf("%s: a file with an inline type %s", c.name, mime)
			}
		}
	}
}

func TestCleanName(t *testing.T) {
	for in, want := range map[string]string{
		"":                                 "file",
		"...":                              "file",
		".bashrc":                          "bashrc",
		`C:\Users\x\photo.jpg`:             "photo.jpg",
		"a\u202eexe.txt":                   "aexe.txt", // bidi override (Cf) dropped
		"tab\there.png":                    "tabhere.png",
		strings.Repeat("n", 300) + ".jpeg": strings.Repeat("n", 175) + ".jpeg",
	} {
		if got := cleanName(in); got != want {
			t.Errorf("cleanName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestExifOrientationMalformed(t *testing.T) {
	for _, b := range [][]byte{nil, {0xff, 0xd8}, {0xff, 0xd8, 0xff, 0xe1, 0xff, 0xff}, []byte("\xff\xd8\xff\xe1\x00\x10Exif\x00\x00MM\x00\x2a\xff\xff\xff\xff")} {
		if o := exifOrientation(b); o != 1 {
			t.Errorf("%x: %d", b, o)
		}
	}
}
