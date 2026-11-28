package access

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"sort"
	"time"

	"github.com/Battleroid/loom/internal/auth"
)

// The loom_view cookie (docs/contracts.md, "Share links").
//
// One cookie holds every board the browser opened a view link for: a list
// of (link id, board id, link expiry) grants, JSON sealed with AES-GCM
// (auth.Sealer, label "loom view cookie v1"), so it can be neither read
// nor forged. It is HttpOnly, SameSite=Lax, Secure on https, and
// path-scoped: the same value is set once per path that serves board
// content (ViewCookiePaths), and never reaches /api/projects, /admin or
// any other route. A grant is only a claim; Resolve still checks the
// share_links row on every request.
const (
	ViewCookieName = "loom_view"
	viewCookieAge  = 30 * 24 * time.Hour // refreshed whenever a link is opened
	maxGrants      = 20                  // newest kept
)

// ViewCookiePaths are the path prefixes the cookie is set for: the board
// page, its API (ticket), link previews, media and unfurl assets, and /s/ itself (so a
// second link adds to the grants instead of replacing them).
var ViewCookiePaths = []string{"/b/", "/api/boards/", "/api/unfurl/", "/m/", "/u/", "/s/"}

// ViewCookie seals and opens the cookie.
type ViewCookie struct {
	seal   *auth.Sealer
	secure bool
	now    func() time.Time
}

type cookieGrant struct {
	L string `json:"l"`
	B string `json:"b"`
	E int64  `json:"e,omitempty"` // unix s; 0: no expiry
	T int64  `json:"t"`           // unix s the grant was added (newest kept)
}

type cookieBody struct {
	V int           `json:"v"`
	G []cookieGrant `json:"g"`
}

// NewViewCookie derives the sealing key from secret.
func NewViewCookie(secret []byte, secure bool) (*ViewCookie, error) {
	s, err := auth.NewSealer("loom view cookie v1", secret)
	if err != nil {
		return nil, err
	}
	return &ViewCookie{seal: s, secure: secure, now: time.Now}, nil
}

// WithClock replaces the clock (tests).
func (c *ViewCookie) WithClock(now func() time.Time) *ViewCookie { c.now = now; return c }

func (c *ViewCookie) open(r *http.Request) []cookieGrant {
	ck, err := r.Cookie(ViewCookieName)
	if err != nil || ck.Value == "" || len(ck.Value) > 4096 {
		return nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(ck.Value)
	if err != nil {
		return nil
	}
	pt, err := c.seal.Open(ViewCookieName, raw)
	if err != nil {
		return nil
	}
	var body cookieBody
	if json.Unmarshal(pt, &body) != nil || body.V != 1 {
		return nil
	}
	// An expired grant is kept for a while: the request still names the
	// link, so the server answers 403 (link gone) rather than 401 (sign
	// in), and the canvas stops instead of retrying.
	stale := c.now().Add(-viewCookieAge).Unix()
	out := body.G[:0]
	for _, g := range body.G {
		if g.L != "" && g.B != "" && (g.E == 0 || g.E > stale) {
			out = append(out, g)
		}
	}
	return out
}

// Grant returns the request's grant for boardID, or nil.
func (c *ViewCookie) Grant(r *http.Request, boardID string) *ViewLink {
	for _, g := range c.open(r) {
		if g.B == boardID {
			v := &ViewLink{LinkID: g.L, BoardID: g.B}
			if g.E != 0 {
				v.Expires = time.Unix(g.E, 0)
			}
			return v
		}
	}
	return nil
}

// Add writes the cookie with v added (replacing any grant for the same
// board), keeping the newest maxGrants.
func (c *ViewCookie) Add(w http.ResponseWriter, r *http.Request, v ViewLink) error {
	gs := c.open(r)
	kept := gs[:0]
	for _, g := range gs {
		if g.B != v.BoardID {
			kept = append(kept, g)
		}
	}
	ng := cookieGrant{L: v.LinkID, B: v.BoardID, T: c.now().Unix()}
	if !v.Expires.IsZero() {
		ng.E = v.Expires.Unix()
	}
	kept = append(kept, ng)
	sort.SliceStable(kept, func(i, j int) bool { return kept[i].T > kept[j].T })
	if len(kept) > maxGrants {
		kept = kept[:maxGrants]
	}
	return c.store(w, kept)
}

// Remove writes the cookie without the grant for boardID (someone who now
// has a role of their own there). It writes nothing when the request holds
// no such grant, and clears the cookie when none is left.
func (c *ViewCookie) Remove(w http.ResponseWriter, r *http.Request, boardID string) error {
	gs := c.open(r)
	kept := make([]cookieGrant, 0, len(gs))
	for _, g := range gs {
		if g.B != boardID {
			kept = append(kept, g)
		}
	}
	switch {
	case len(kept) == len(gs):
		return nil
	case len(kept) == 0:
		c.Clear(w)
		return nil
	}
	return c.store(w, kept)
}

func (c *ViewCookie) store(w http.ResponseWriter, kept []cookieGrant) error {
	pt, err := json.Marshal(cookieBody{V: 1, G: kept})
	if err != nil {
		return err
	}
	sealed, err := c.seal.Seal(ViewCookieName, pt)
	if err != nil {
		return err
	}
	c.write(w, base64.RawURLEncoding.EncodeToString(sealed), int(viewCookieAge.Seconds()))
	return nil
}

// Clear removes the cookie on every path.
func (c *ViewCookie) Clear(w http.ResponseWriter) { c.write(w, "", -1) }

func (c *ViewCookie) write(w http.ResponseWriter, value string, maxAge int) {
	for _, p := range ViewCookiePaths {
		http.SetCookie(w, &http.Cookie{ // #nosec G124 -- Secure follows the public URL scheme
			Name: ViewCookieName, Value: value, Path: p, MaxAge: maxAge,
			Secure: c.secure, HttpOnly: true, SameSite: http.SameSiteLaxMode,
		})
	}
}
