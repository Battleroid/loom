package exportimport

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/Battleroid/loom/internal/web"
)

// errNotExport is the answer for anything that is not a loom export.
var errNotExport = web.Errorf(http.StatusUnprocessableEntity, "This file is not a loom export.")

func bad(format string, a ...any) error {
	return web.Errorf(http.StatusUnprocessableEntity, "This export can't be imported: "+format, a...)
}

// errBadSHA marks an entry whose bytes do not match the manifest.
var errBadSHA = errors.New("sha256 mismatch")

// archive is a validated export, opened for reading. Its entries are
// reached only through files (whitelisted names), never by deriving a
// disk path from a name.
type archive struct {
	zr       *zip.ReadCloser
	files    map[string]*zip.File
	want     map[string]FileEntry // from the manifest
	manifest Manifest
	media    []MediaMeta
	unfurls  []UnfurlMeta
	budget   *budget
}

// budget caps the bytes actually decompressed across the whole import.
type budget struct{ left int64 }

func (a *archive) Close() error { return a.zr.Close() }

// openArchive opens path and checks every entry against the rules in
// docs/export-format.md ("Import checks"). It reads only the JSON
// metadata; Open verifies each entry's sha256 as it is read later.
func openArchive(path string, maxTotal int64) (*archive, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return nil, errNotExport
	}
	a := &archive{zr: zr, files: map[string]*zip.File{}, want: map[string]FileEntry{}, budget: &budget{left: maxTotal}}
	if err := a.check(maxTotal); err != nil {
		_ = zr.Close()
		return nil, err
	}
	return a, nil
}

// checkName refuses names that could escape a folder or mean something
// different on another system, whatever the whitelist says.
func checkName(name string) error {
	switch {
	case name == "" || !utf8.ValidString(name):
		return bad("an entry has an empty or unreadable name.")
	case strings.HasPrefix(name, "/") || strings.HasPrefix(name, `\`) || path.IsAbs(name) || (len(name) > 1 && name[1] == ':'):
		return bad("entry %q has an absolute path.", name)
	case strings.Contains(name, `\`) || strings.ContainsRune(name, 0):
		return bad("entry %q has a backslash or NUL in its name.", name)
	}
	for _, seg := range strings.Split(name, "/") {
		if seg == ".." {
			return bad("entry %q points outside the archive.", name)
		}
	}
	if path.Clean(name) != name {
		return bad("entry %q has an unclean path.", name)
	}
	return nil
}

func (a *archive) check(maxTotal int64) error {
	if len(a.zr.File) > maxEntries {
		return bad("it has more than %d entries.", maxEntries)
	}
	var total uint64
	lower := map[string]bool{}
	for _, f := range a.zr.File {
		if err := checkName(f.Name); err != nil {
			return err
		}
		if f.Mode()&fs.ModeType != 0 || strings.HasSuffix(f.Name, "/") {
			return bad("entry %q is a link or a folder, not a file.", f.Name)
		}
		if f.Method != zip.Store && f.Method != zip.Deflate {
			return bad("entry %q uses an unsupported compression method.", f.Name)
		}
		key := strings.ToLower(f.Name)
		if lower[key] {
			return bad("entry %q appears twice.", f.Name)
		}
		lower[key] = true
		total += f.UncompressedSize64
		if total > uint64(maxTotal) {
			return bad("it would unpack to more than %s.", humanSize(maxTotal))
		}
		if f.UncompressedSize64 > ratioFloor && f.UncompressedSize64 > maxRatio*f.CompressedSize64 {
			return bad("entry %q is compressed suspiciously well (a zip bomb?).", f.Name)
		}
		a.files[f.Name] = f
	}
	mf := a.files[manifestName]
	if mf == nil {
		return errNotExport
	}
	b, err := a.readRaw(mf, maxMetaJSON)
	if err != nil {
		return err
	}
	var probe struct {
		Format *int `json:"format"`
	}
	if err := decodeJSON(b, &probe); err != nil || probe.Format == nil {
		return errNotExport
	}
	if *probe.Format > Format {
		return web.Errorf(http.StatusUnprocessableEntity, "Export format %d is newer than this server supports.", *probe.Format)
	}
	if *probe.Format != Format {
		return errNotExport
	}
	if err := decodeJSON(b, &a.manifest); err != nil {
		return bad("manifest.json is malformed.")
	}
	m := &a.manifest

	// Every entry is listed with its sha256, and every listed entry exists.
	for _, fe := range m.Files {
		if _, dup := a.want[fe.Path]; dup {
			return bad("manifest.json lists %q twice.", fe.Path)
		}
		f := a.files[fe.Path]
		if f == nil || fe.Path == manifestName {
			return bad("manifest.json lists %q, which the archive does not hold.", fe.Path)
		}
		if !reSHA.MatchString(fe.SHA256) || fe.Size < 0 || uint64(fe.Size) != f.UncompressedSize64 {
			return bad("manifest.json has a bad size or sha256 for %q.", fe.Path)
		}
		a.want[fe.Path] = fe
	}
	for name := range a.files {
		if name == manifestName {
			continue
		}
		if _, ok := a.want[name]; !ok {
			return bad("entry %q is not listed in manifest.json.", name)
		}
	}

	// Boards.
	if len(m.Boards) > maxBoards {
		return bad("it has more than %d boards.", maxBoards)
	}
	boards := map[string]bool{}
	var docs uint64
	for _, b := range m.Boards {
		if !sourceID.MatchString(b.ID) || boards[b.ID] {
			return bad("board id %q is invalid or repeated.", b.ID)
		}
		boards[b.ID] = true
		f := a.files["boards/"+b.ID+"/doc.json"]
		if f == nil {
			return bad("board %q has no doc.json.", b.ID)
		}
		if docs += f.UncompressedSize64; docs > maxDocsTotal {
			return bad("its boards together are larger than %s.", humanSize(maxDocsTotal))
		}
	}

	// Media.
	mediaFiles := map[string]bool{}
	if f := a.files[mediaJSON]; f != nil {
		b, err := a.readVerified(f, maxMetaJSON)
		if err != nil {
			return err
		}
		if err := decodeJSON(b, &a.media); err != nil {
			return bad("media.json is malformed.")
		}
	}
	for _, md := range a.media {
		f := a.files["media/"+md.ID]
		switch {
		case !sourceID.MatchString(md.ID) || mediaFiles[md.ID]:
			return bad("media id %q is invalid or repeated.", md.ID)
		case !boards[md.Board]:
			return bad("media %q belongs to a board the export does not have.", md.ID)
		case f == nil:
			return bad("media %q has no file.", md.ID)
		case md.Size <= 0 || uint64(md.Size) != f.UncompressedSize64:
			return bad("media %q has the wrong size.", md.ID)
		}
		mediaFiles[md.ID] = true
	}

	// Unfurls.
	assetFiles := map[string]bool{}
	unfurlIDs := map[string]bool{}
	if f := a.files[unfurlsJSON]; f != nil {
		b, err := a.readVerified(f, maxMetaJSON)
		if err != nil {
			return err
		}
		if err := decodeJSON(b, &a.unfurls); err != nil {
			return bad("unfurls.json is malformed.")
		}
	}
	for _, u := range a.unfurls {
		if !sourceID.MatchString(u.ID) || unfurlIDs[u.ID] {
			return bad("unfurl id %q is invalid or repeated.", u.ID)
		}
		unfurlIDs[u.ID] = true
		for _, as := range u.Assets {
			f := a.files["unfurl-assets/"+as.ID]
			switch {
			case !sourceID.MatchString(as.ID) || assetFiles[as.ID]:
				return bad("unfurl asset id %q is invalid or repeated.", as.ID)
			case f == nil:
				return bad("unfurl asset %q has no file.", as.ID)
			case as.Size < 0 || uint64(as.Size) != f.UncompressedSize64 || f.UncompressedSize64 > maxAsset:
				return bad("unfurl asset %q has the wrong size.", as.ID)
			}
			assetFiles[as.ID] = true
		}
	}

	// Nothing else: every entry is one of the names the format defines.
	for name := range a.files {
		switch {
		case name == manifestName || name == mediaJSON || name == unfurlsJSON:
		case reBoardFile.MatchString(name):
			if !boards[reBoardFile.FindStringSubmatch(name)[1]] {
				return bad("entry %q belongs to a board the manifest does not list.", name)
			}
		case reMediaFile.MatchString(name):
			if !mediaFiles[reMediaFile.FindStringSubmatch(name)[1]] {
				return bad("entry %q is not listed in media.json.", name)
			}
		case reUnfurlFile.MatchString(name):
			if !assetFiles[reUnfurlFile.FindStringSubmatch(name)[1]] {
				return bad("entry %q is not listed in unfurls.json.", name)
			}
		default:
			return bad("entry %q is not part of the format.", name)
		}
	}
	return nil
}

// readRaw reads a whole entry of at most max bytes, without a sha check
// (manifest.json, which holds the shas).
func (a *archive) readRaw(f *zip.File, max int64) ([]byte, error) {
	if f.UncompressedSize64 > uint64(max) {
		return nil, bad("entry %q is too large.", f.Name)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, bad("entry %q can't be read.", f.Name)
	}
	defer func() { _ = rc.Close() }()
	b, err := io.ReadAll(a.limited(rc, max, f.Name))
	if err != nil {
		return nil, readErr(f.Name, err)
	}
	return b, nil
}

// readVerified reads a whole entry and checks its sha256.
func (a *archive) readVerified(f *zip.File, max int64) ([]byte, error) {
	if f.UncompressedSize64 > uint64(max) {
		return nil, bad("entry %q is too large.", f.Name)
	}
	r, closer, err := a.Open(f.Name)
	if err != nil {
		return nil, err
	}
	defer closer()
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, readErr(f.Name, err)
	}
	return b, nil
}

func readErr(name string, err error) error {
	var ae *web.APIError
	if errors.As(err, &ae) {
		return err
	}
	if errors.Is(err, errBadSHA) {
		return bad("entry %q does not match its sha256 in manifest.json.", name)
	}
	return bad("entry %q is damaged (%v).", name, err)
}

// Open reads entry name, checking at EOF that its bytes match the
// manifest's sha256 (the error wraps errBadSHA otherwise).
func (a *archive) Open(name string) (io.Reader, func(), error) {
	f, fe := a.files[name], a.want[name]
	if f == nil || fe.Path == "" {
		return nil, nil, bad("entry %q is missing.", name)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, nil, bad("entry %q can't be read.", name)
	}
	return &shaReader{r: a.limited(rc, int64(f.UncompressedSize64), name), h: sha256.New(), want: fe.SHA256}, func() { _ = rc.Close() }, nil
}

func (a *archive) limited(r io.Reader, max int64, name string) io.Reader {
	return &limitReader{r: r, left: max, name: name, b: a.budget}
}

// limitReader fails once more than left bytes come out of one entry, or
// the import's whole budget is spent: the count is of bytes actually
// decompressed, whatever the headers declare.
type limitReader struct {
	r    io.Reader
	left int64
	name string
	b    *budget
}

func (l *limitReader) Read(p []byte) (int, error) {
	n, err := l.r.Read(p)
	l.left -= int64(n)
	l.b.left -= int64(n)
	if l.left < 0 {
		return n, bad("entry %q is larger than it says.", l.name)
	}
	if l.b.left < 0 {
		return n, bad("it unpacks to more than its limit.")
	}
	return n, err
}

type shaReader struct {
	r io.Reader
	h interface {
		Write([]byte) (int, error)
		Sum([]byte) []byte
	}
	want string
}

func (s *shaReader) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	_, _ = s.h.Write(p[:n])
	if errors.Is(err, io.EOF) && hex.EncodeToString(s.h.Sum(nil)) != s.want {
		return n, fmt.Errorf("%w", errBadSHA)
	}
	return n, err
}
