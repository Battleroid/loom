package unfurl

import (
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Providers.
const (
	YouTube   = "youtube"
	X         = "x"
	Instagram = "instagram"
	Web       = "web"
)

// MaxURL is the longest URL loom unfurls.
const MaxURL = 2048

// ErrBadURL means the URL is not an absolute http(s) URL loom can unfurl.
var ErrBadURL = errors.New("unfurl: not an http(s) URL")

// Target is a classified URL.
type Target struct {
	Provider string
	URL      string // canonical URL (what is fetched and stored)
	Key      string // cache key: one per distinct preview
	ID       string // YouTube video id, X status id, Instagram shortcode
	User     string // X screen name from the URL, if any
	Start    int    // YouTube start time in seconds
	Short    bool   // YouTube Shorts (portrait)
	Kind     string // Instagram path kind: p, reel or tv
}

var (
	ytID    = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)
	xID     = regexp.MustCompile(`^[0-9]{1,20}$`)
	xUser   = regexp.MustCompile(`^[A-Za-z0-9_]{1,15}$`)
	igCode  = regexp.MustCompile(`^[A-Za-z0-9_-]{5,64}$`)
	ytStart = regexp.MustCompile(`^(?:(\d+)h)?(?:(\d+)m)?(?:(\d+)s?)?$`)
)

// Classify parses raw and decides which provider handles it.
func Classify(raw string) (Target, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > MaxURL {
		return Target{}, ErrBadURL
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Opaque != "" {
		return Target{}, ErrBadURL
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	u.Fragment, u.RawFragment = "", ""
	host := strings.TrimPrefix(u.Hostname(), "www.")
	segs := splitPath(u.Path)

	switch host {
	case "youtube.com", "m.youtube.com", "music.youtube.com", "youtube-nocookie.com", "youtu.be":
		if t, ok := youtube(host, segs, u.Query()); ok {
			return t, nil
		}
	case "x.com", "twitter.com", "mobile.twitter.com", "mobile.x.com":
		if t, ok := xStatus(segs); ok {
			return t, nil
		}
	case "instagram.com", "m.instagram.com":
		if t, ok := instagram(segs); ok {
			return t, nil
		}
	}
	if (u.Scheme == "http" && u.Port() == "80") || (u.Scheme == "https" && u.Port() == "443") {
		u.Host = u.Hostname()
	}
	if u.Path == "" {
		u.Path = "/"
	}
	s := u.String()
	return Target{Provider: Web, URL: s, Key: "web:" + s}, nil
}

func splitPath(p string) []string {
	var out []string
	for _, s := range strings.Split(p, "/") {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func youtube(host string, segs []string, q url.Values) (Target, bool) {
	var id string
	short := false
	switch {
	case host == "youtu.be" && len(segs) >= 1:
		id = segs[0]
	case len(segs) == 1 && segs[0] == "watch":
		id = q.Get("v")
	case len(segs) >= 2 && (segs[0] == "embed" || segs[0] == "live" || segs[0] == "v" || segs[0] == "e"):
		id = segs[1]
	case len(segs) >= 2 && segs[0] == "shorts":
		id, short = segs[1], true
	}
	if !ytID.MatchString(id) {
		return Target{}, false
	}
	start := parseStart(q.Get("t"))
	if start == 0 {
		start = parseStart(q.Get("start"))
	}
	canon := "https://www.youtube.com/watch?v=" + id
	if short {
		canon = "https://www.youtube.com/shorts/" + id
	}
	if start > 0 {
		canon += map[bool]string{true: "?", false: "&"}[short] + "t=" + strconv.Itoa(start)
	}
	return Target{Provider: YouTube, URL: canon, Key: "youtube:" + id + ":" + strconv.Itoa(start), ID: id, Start: start, Short: short}, true
}

// parseStart reads a YouTube start time: "90", "90s", "1m30s", "1h2m3s".
func parseStart(s string) int {
	m := ytStart.FindStringSubmatch(strings.ToLower(strings.TrimSpace(s)))
	if m == nil || s == "" {
		return 0
	}
	n := 0
	for i, mult := range []int{3600, 60, 1} {
		if m[i+1] != "" {
			v, err := strconv.Atoi(m[i+1])
			if err != nil || v > 1_000_000 {
				return 0
			}
			n += v * mult
		}
	}
	if n > 86400*7 {
		return 0
	}
	return n
}

func xStatus(segs []string) (Target, bool) {
	var user, id string
	switch {
	case len(segs) >= 3 && (segs[1] == "status" || segs[1] == "statuses") && segs[0] != "i":
		user, id = segs[0], segs[2]
	case len(segs) >= 4 && segs[0] == "i" && segs[1] == "web" && segs[2] == "status":
		id = segs[3]
	case len(segs) >= 3 && segs[0] == "i" && segs[1] == "status":
		id = segs[2]
	}
	if !xID.MatchString(id) {
		return Target{}, false
	}
	if user != "" && !xUser.MatchString(user) {
		return Target{}, false
	}
	canon := "https://x.com/i/status/" + id
	if user != "" {
		canon = "https://x.com/" + user + "/status/" + id
	}
	return Target{Provider: X, URL: canon, Key: "x:" + id, ID: id, User: user}, true
}

func instagram(segs []string) (Target, bool) {
	// /p/{code}/, /reel/{code}/, /reels/{code}/, /tv/{code}/, and the same under /{user}/.
	for i := 0; i+1 < len(segs) && i <= 1; i++ {
		kind := segs[i]
		if kind == "reels" {
			kind = "reel"
		}
		if (kind == "p" || kind == "reel" || kind == "tv") && igCode.MatchString(segs[i+1]) {
			code := segs[i+1]
			return Target{Provider: Instagram, URL: "https://www.instagram.com/" + kind + "/" + code + "/", Key: "instagram:" + code, ID: code, Kind: kind}, true
		}
	}
	return Target{}, false
}

// EmbedFor is the live player for t, or nil. Only the three frame-src
// origins of the CSP ever appear here.
func EmbedFor(t Target) *Embed {
	switch t.Provider {
	case YouTube:
		src := "https://www.youtube-nocookie.com/embed/" + t.ID + "?autoplay=1&rel=0"
		if t.Start > 0 {
			src += "&start=" + strconv.Itoa(t.Start)
		}
		aspect := 16.0 / 9.0
		if t.Short {
			aspect = 9.0 / 16.0
		}
		return &Embed{Kind: "iframe", Src: src, Aspect: round3(aspect)}
	case X:
		return &Embed{Kind: "iframe", Src: "https://platform.twitter.com/embed/Tweet.html?id=" + t.ID + "&dnt=true", Aspect: 0, Height: 0}
	case Instagram:
		return &Embed{Kind: "iframe", Src: "https://www.instagram.com/p/" + t.ID + "/embed/", Aspect: 0, Height: 0}
	}
	return nil
}

func round3(f float64) float64 { return float64(int(f*1000+0.5)) / 1000 }
