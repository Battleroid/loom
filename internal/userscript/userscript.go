// Package userscript serves loom's browser userscript: "→ loom" buttons on X
// and Instagram posts that send a post's permalink to the user's library
// (POST /api/library/items with an API key). The script is an embedded
// template with this instance's origin, host and version filled in, so the
// user installs it straight from their own loom and only pastes a key.
//
// The values are filled with plain string replacement, never text/template:
// the metadata block gets values reduced to printable ASCII without spaces
// (a line terminator there would start a new metadata line, or end the
// comment and start code), and the script body gets the origin as a JSON
// string literal, which is also a valid, inert JS string literal.
package userscript

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/Battleroid/loom/internal/web"
)

//go:embed loom.user.js.tmpl
var source string

// Path is where the script is served. It ends in .user.js, which is what
// Violentmonkey and Tampermonkey look for to offer an install.
const Path = "/userscript/loom.user.js"

// Deps are what the service needs.
type Deps struct {
	PublicURL *url.URL         // LOOM_PUBLIC_URL
	Version   string           // internal/version.Version: a semver, or "dev"
	Now       func() time.Time // the dev version's clock; nil: time.Now
}

// Service serves the script.
type Service struct {
	body    []byte
	etag    string
	modTime time.Time
}

// New renders the script once: everything in it is fixed for the process.
func New(d Deps) *Service {
	if d.Now == nil {
		d.Now = time.Now
	}
	now := d.Now().UTC()
	body := Render(d.PublicURL, ScriptVersion(d.Version, now))
	sum := sha256.Sum256(body)
	return &Service{body: body, etag: `"` + base64.RawURLEncoding.EncodeToString(sum[:12]) + `"`, modTime: now}
}

// Register adds the route. It is public: the script holds nothing secret,
// and a userscript manager fetches it (and its updates) without a session.
func (s *Service) Register(r *web.Router) {
	r.HandleFunc("GET "+Path, s.serve, web.Public(), web.PasswordChange())
}

func (s *Service) serve(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "text/javascript; charset=utf-8")
	h.Set("Content-Disposition", `inline; filename="loom.user.js"`)
	h.Set("Cache-Control", "no-cache")
	h.Set("ETag", s.etag)
	http.ServeContent(w, r, "loom.user.js", s.modTime, bytes.NewReader(s.body))
}

// semver is a release version as release-please writes it.
var semver = regexp.MustCompile(`^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$`)

// ScriptVersion is the script's @version. A release keeps loom's version, so
// the manager offers the update that comes with an upgrade. A dev build
// (anything that is not a semver) gets 0.0.0.<UTC start time>, which sorts
// below every release and above every earlier dev start.
func ScriptVersion(v string, now time.Time) string {
	if semver.MatchString(v) {
		return v
	}
	return "0.0.0." + now.UTC().Format("20060102150405")
}

// Render fills the template for an instance.
func Render(public *url.URL, version string) []byte {
	origin, host := "", ""
	if public != nil {
		origin = public.Scheme + "://" + public.Host
		host = public.Hostname()
	}
	return render(origin, host, version)
}

func render(origin, host, version string) []byte {
	lit, err := json.Marshal(origin) // escapes quotes, backslashes, <, >, &, controls, U+2028 and U+2029
	if err != nil {
		lit = []byte(`""`)
	}
	return []byte(strings.NewReplacer(
		"{{ORIGIN_JSON}}", string(lit),
		"{{ORIGIN}}", metaValue(origin),
		"{{HOST}}", metaValue(host),
		"{{VERSION}}", metaValue(version),
	).Replace(source))
}

// metaValue keeps only printable ASCII without spaces, so a value can never
// end its metadata line (CR, LF, U+2028, U+2029) or split into two values.
func metaValue(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if c := s[i]; c > ' ' && c < 0x7f {
			b.WriteByte(c)
		}
	}
	if b.Len() == 0 {
		return "invalid"
	}
	return b.String()
}
