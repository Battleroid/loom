package unfurl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/Battleroid/loom/internal/netguard"
)

// Unfurl is UnfurlJSON (docs/contracts.md). Stored and served as is; in a
// Draft the media, thumb and icon URLs are still the remote ones.
type Unfurl struct {
	ID          string  `json:"id"`
	URL         string  `json:"url"`
	Provider    string  `json:"provider"`
	Title       string  `json:"title"`
	Author      string  `json:"author"`
	AuthorURL   string  `json:"authorUrl"`
	Description string  `json:"description"`
	SiteName    string  `json:"siteName"`
	Text        string  `json:"text"`
	Media       []Media `json:"media"`
	Thumb       string  `json:"thumb"`
	Icon        string  `json:"icon"`
	Embed       *Embed  `json:"embed"`
}

// Media is one image or re-hosted video.
type Media struct {
	Kind   string `json:"kind"` // image or video
	URL    string `json:"url"`
	Poster string `json:"poster"`
	W      int    `json:"w"`
	H      int    `json:"h"`
	// Alt are remote fallbacks for URL, tried in order (drafts only).
	Alt []string `json:"-"`
}

// Embed is the live player behind click-to-play.
type Embed struct {
	Kind   string  `json:"kind"`
	Src    string  `json:"src"`
	Aspect float64 `json:"aspect"`
	Height int     `json:"height"`
}

// Getter fetches one URL. *netguard.Client is the production one; the
// fixture getter (LOOM_UNFURL_FIXTURES, tests only) serves files.
type Getter interface {
	Get(ctx context.Context, r netguard.Request) (*netguard.Response, error)
}

// Draft is a fetched preview before its media are re-hosted.
type Draft struct {
	Unfurl
	// OK is false when nothing came back from the provider and the card is
	// built from the URL alone.
	OK    bool
	Trace []string
}

func (d *Draft) tracef(format string, a ...any) { d.Trace = append(d.Trace, fmt.Sprintf(format, a...)) }

// Fetcher reads previews from providers.
type Fetcher struct {
	Get       Getter
	MetaToken string // Instagram Graph oEmbed; "" skips it
	// MaxVideo is LOOM_MAX_UNFURL_VIDEO: X videos pick the best mp4 variant
	// expected to fit (0: no limit).
	MaxVideo int64
}

// GraphVersion is the Graph API version for Instagram oEmbed.
const GraphVersion = "v23.0"

// maxMedia is how many pictures and videos one preview keeps (an Instagram
// carousel holds up to 20; X posts at most 4).
const maxMedia = 10

// Fetch builds a draft for t. It never fails: with nothing from the
// provider it returns a minimal card from the URL (OK false).
func (f *Fetcher) Fetch(ctx context.Context, t Target) *Draft {
	d := &Draft{Unfurl: Unfurl{URL: t.URL, Provider: t.Provider, Media: []Media{}, Embed: EmbedFor(t)}}
	switch t.Provider {
	case YouTube:
		f.youtube(ctx, t, d)
	case X:
		f.x(ctx, t, d)
	case Instagram:
		f.instagram(ctx, t, d)
	default:
		f.web(ctx, t, d)
	}
	if d.Title == "" && d.Text == "" && len(d.Media) == 0 {
		d.OK = false
	}
	Minimal(t, &d.Unfurl)
	if len(d.Media) > maxMedia {
		d.Media = d.Media[:maxMedia]
	}
	return d
}

// Minimal fills the fields a card needs from the URL alone.
func Minimal(t Target, u *Unfurl) {
	host := ""
	if pu, err := url.Parse(t.URL); err == nil {
		host = strings.TrimPrefix(pu.Hostname(), "www.")
	}
	if u.SiteName == "" {
		u.SiteName = map[string]string{YouTube: "YouTube", X: "X", Instagram: "Instagram"}[t.Provider]
		if u.SiteName == "" {
			u.SiteName = host
		}
	}
	if u.Title == "" && u.Text == "" {
		switch t.Provider {
		case YouTube:
			u.Title = "YouTube video"
		case X:
			u.Title = "Post on X"
		case Instagram:
			u.Title = "Instagram post"
		default:
			u.Title = webTitleFromURL(t.URL, host)
		}
	}
	if u.Media == nil {
		u.Media = []Media{}
	}
	if u.Embed == nil {
		u.Embed = EmbedFor(t)
	}
}

func webTitleFromURL(raw, host string) string {
	pu, err := url.Parse(raw)
	if err != nil {
		return host
	}
	p := strings.Trim(pu.Path, "/")
	if p == "" {
		return host
	}
	segs := strings.Split(p, "/")
	last, _ := url.PathUnescape(segs[len(segs)-1])
	last = strings.TrimSuffix(last, ".html")
	last = strings.NewReplacer("-", " ", "_", " ").Replace(last)
	if last = cleanText(last); last == "" {
		return host
	}
	return capRunes(last, 120)
}

func (f *Fetcher) getJSON(ctx context.Context, d *Draft, label, u string, v any) bool {
	res, err := f.Get.Get(ctx, netguard.Request{URL: u, Accept: "application/json"})
	if err != nil {
		d.tracef("%s: %s", label, errText(err))
		return false
	}
	if err := json.Unmarshal(res.Body, v); err != nil {
		d.tracef("%s: bad JSON: %v", label, err)
		return false
	}
	d.tracef("%s: ok", label)
	return true
}

func (f *Fetcher) getPage(ctx context.Context, d *Draft, label, u, ua string) (*page, *netguard.Response) {
	res, err := f.Get.Get(ctx, netguard.Request{URL: u, Accept: "text/html,application/xhtml+xml;q=0.9,*/*;q=0.5", UserAgent: ua})
	if err != nil {
		d.tracef("%s: %s", label, errText(err))
		return nil, nil
	}
	d.tracef("%s: %d, %d bytes", label, res.Status, len(res.Body))
	return parsePage(res.Body, res.URL), res
}

// ---- YouTube ---------------------------------------------------------------

type oembed struct {
	Title       string          `json:"title"`
	AuthorName  string          `json:"author_name"`
	AuthorURL   string          `json:"author_url"`
	HTML        string          `json:"html"`
	Thumb       string          `json:"thumbnail_url"`
	ThumbWidth  json.RawMessage `json:"thumbnail_width"`
	ThumbHeight json.RawMessage `json:"thumbnail_height"`
}

func rawInt(m json.RawMessage) int {
	s := strings.Trim(string(m), `"`)
	n, _ := strconv.Atoi(s)
	if n < 0 || n > 100000 {
		return 0
	}
	return n
}

func (f *Fetcher) youtube(ctx context.Context, t Target, d *Draft) {
	var o oembed
	watch := "https://www.youtube.com/watch?v=" + t.ID
	if f.getJSON(ctx, d, "youtube oembed", "https://www.youtube.com/oembed?format=json&url="+url.QueryEscape(watch), &o) {
		d.OK = true
		d.Title = cleanText(o.Title)
		d.Author = cleanText(o.AuthorName)
		d.AuthorURL = httpURL(o.AuthorURL)
	}
	// Every video has hqdefault (480x360, letterboxed); most have maxres.
	hq := "https://i.ytimg.com/vi/" + t.ID + "/hqdefault.jpg"
	alts := []string{hq}
	if th := httpURL(o.Thumb); th != "" && th != hq {
		alts = []string{th, hq}
	}
	d.Media = []Media{{Kind: "image", URL: "https://i.ytimg.com/vi/" + t.ID + "/maxresdefault.jpg", Alt: alts}}
	d.Icon = "https://www.youtube.com/favicon.ico"
	d.SiteName = "YouTube"
}

// ---- X ---------------------------------------------------------------------

func (f *Fetcher) x(ctx context.Context, t Target, d *Draft) {
	d.SiteName = "X"
	status := t.URL
	// The syndication endpoint has every photo and video of the post
	// (xsynd.go). Its text stops at 280 characters for a long post
	// (note_tweet), so oEmbed still supplies the text then.
	if f.syndication(ctx, t, d) {
		d.OK = true
		if d.Title == "" && d.Author != "" {
			d.Title = d.Author + " on X"
		}
		if d.Icon == "" {
			d.Icon = "https://abs.twimg.com/favicons/twitter.3.ico"
		}
		return
	}
	d.Media, d.Text, d.Author, d.AuthorURL, d.Icon = nil, "", "", "", ""
	var o oembed
	if f.getJSON(ctx, d, "x oembed", "https://publish.twitter.com/oembed?url="+url.QueryEscape(status)+"&omit_script=1&dnt=true", &o) {
		d.OK = true
		d.Author = cleanText(o.AuthorName)
		d.AuthorURL = httpURL(o.AuthorURL)
		d.Text = tweetText(o.HTML)
	}
	// oEmbed carries no media. The status page's OpenGraph does, for a
	// plain client with loom's own user agent (checked from the maintainer's
	// network, Nov 2026). A post without media has the author's avatar
	// there instead, which becomes the card's icon.
	p, _ := f.getPage(ctx, d, "x.com opengraph", status, "")
	if p != nil {
		img := p.first("og:image", "twitter:image")
		switch {
		case img == "":
			d.tracef("x.com opengraph: no og:image")
		case strings.Contains(img, "/profile_images/"):
			d.Icon = p.abs(img)
		default:
			if u := p.abs(img); u != "" {
				d.Media = append(d.Media, Media{Kind: "image", URL: u, W: atoi(p.first("og:image:width")), H: atoi(p.first("og:image:height"))})
				d.OK = true
			}
		}
		if d.Title == "" {
			d.Title = p.first("og:title")
		}
		if d.Author == "" {
			if m := xTitle.FindStringSubmatch(p.first("og:title")); m != nil {
				d.Author, d.AuthorURL = m[1], "https://x.com/"+m[2]
				d.OK = true
			}
		}
		if d.Text == "" {
			d.Text = p.first("og:description", "twitter:description")
		}
	}
	if d.Title == "" && d.Author != "" {
		d.Title = d.Author + " on X"
	}
	if d.Icon == "" {
		d.Icon = "https://abs.twimg.com/favicons/twitter.3.ico"
	}
}

// ---- Instagram -------------------------------------------------------------

func (f *Fetcher) instagram(ctx context.Context, t Target, d *Draft) {
	d.SiteName = "Instagram"
	if f.MetaToken != "" {
		var o oembed
		q := url.Values{"url": {t.URL}, "omitscript": {"true"}, "access_token": {f.MetaToken}}
		// The URL carries the token, so the trace names the endpoint only.
		if f.getJSON(ctx, d, "instagram graph oembed", "https://graph.facebook.com/"+GraphVersion+"/instagram_oembed?"+q.Encode(), &o) {
			d.OK = true
			d.Author = cleanText(o.AuthorName)
			if d.Author != "" {
				d.AuthorURL = "https://www.instagram.com/" + url.PathEscape(d.Author) + "/"
			}
			d.Text = cleanText(o.Title)
			if th := httpURL(o.Thumb); th != "" {
				d.Media = append(d.Media, Media{Kind: "image", URL: th, W: rawInt(o.ThumbWidth), H: rawInt(o.ThumbHeight)})
			}
		}
	}
	if len(d.Media) == 0 || d.Text == "" {
		if p, _ := f.getPage(ctx, d, "instagram opengraph", t.URL, ""); p != nil {
			if m := igAuthor.FindStringSubmatch(p.first("twitter:title", "og:title")); m != nil && d.Author == "" {
				d.Author, d.AuthorURL = cleanText(m[1]), "https://www.instagram.com/"+m[2]+"/"
				d.OK = true
			}
			if d.Text == "" {
				d.Text = igCaption(p.first("og:description"))
			}
			if d.Text == "" {
				d.Text = igCaption(p.first("og:title"))
			}
			if len(d.Media) == 0 {
				if u := p.abs(p.first("og:image", "twitter:image")); u != "" {
					d.Media = append(d.Media, Media{Kind: "image", URL: u})
					d.OK = true
				}
			}
		}
	}
	// The embed page is server-rendered and has the whole caption and the
	// uncropped first image (og:image is a 640 px square crop), and its
	// script's contextJSON has every picture of a carousel (igcontext.go).
	// Graph oEmbed, even with a token, gives only one thumbnail, so the
	// page is always read.
	{
		res, err := f.Get.Get(ctx, netguard.Request{URL: "https://www.instagram.com/p/" + t.ID + "/embed/captioned/", Accept: "text/html"})
		if err != nil {
			d.tracef("instagram embed page: %s", errText(err))
		} else {
			d.tracef("instagram embed page: %d, %d bytes", res.Status, len(res.Body))
			e := parseInstagramEmbed(res.Body)
			if e.caption != "" && d.Text == "" {
				d.Text = e.caption
				d.OK = true
			}
			if ms := igContextMedia(res.Body); len(ms) > 0 {
				d.tracef("instagram embed page: %d media in contextJSON", len(ms))
				if len(d.Media) > 0 && d.Media[0].Kind == "image" && ms[0].Kind == "image" {
					ms[0].Alt = append(ms[0].Alt, d.Media[0].URL)
				}
				d.Media = ms
				d.OK = true
			} else if img := absFrom(res, e.image); img != "" {
				if len(d.Media) > 0 && d.Media[0].Kind == "image" {
					d.Media[0] = Media{Kind: "image", URL: img, Alt: []string{d.Media[0].URL}}
				} else if len(d.Media) == 0 {
					d.Media = append(d.Media, Media{Kind: "image", URL: img})
				}
				d.OK = true
			}
			if e.username != "" && d.Author == "" {
				d.Author, d.AuthorURL = e.username, "https://www.instagram.com/"+url.PathEscape(e.username)+"/"
			}
			if av := absFrom(res, e.avatar); av != "" {
				d.Icon = av
			}
		}
	}
	if d.Author != "" {
		d.Title = d.Author + " on Instagram"
	}
	if d.Icon == "" {
		d.Icon = "https://www.instagram.com/favicon.ico"
	}
}

// errText is err for a trace or log line, without the request URL that
// *url.Error carries: its query can hold a secret (the Graph oEmbed
// access_token) and is noise everywhere else.
func errText(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		host := ""
		if u, perr := url.Parse(ue.URL); perr == nil {
			host = u.Host
		}
		return ue.Op + " " + host + ": " + errText(ue.Err)
	}
	return err.Error()
}

func absFrom(res *netguard.Response, ref string) string {
	if ref == "" || res == nil {
		return ""
	}
	return (&page{base: res.URL}).abs(ref)
}

// ---- any web page ----------------------------------------------------------

func (f *Fetcher) web(ctx context.Context, t Target, d *Draft) {
	res, err := f.Get.Get(ctx, netguard.Request{URL: t.URL, Accept: "text/html,application/xhtml+xml;q=0.9,image/*;q=0.8,*/*;q=0.5"})
	if err != nil {
		d.tracef("page: %s", errText(err))
		return
	}
	d.tracef("page: %d, %s, %d bytes", res.Status, res.ContentType, len(res.Body))
	ct := strings.ToLower(res.ContentType)
	switch {
	case strings.HasPrefix(ct, "image/"):
		d.OK = true
		d.Media = []Media{{Kind: "image", URL: res.URL.String()}}
		d.Title = webTitleFromURL(res.URL.String(), res.URL.Hostname())
		return
	case strings.HasPrefix(ct, "video/"):
		d.OK = true
		d.Media = []Media{{Kind: "video", URL: res.URL.String()}}
		d.Title = webTitleFromURL(res.URL.String(), res.URL.Hostname())
		return
	case ct != "" && !strings.Contains(ct, "html") && !strings.Contains(ct, "xml"):
		return
	}
	p := parsePage(res.Body, res.URL)
	d.applyPage(p)
	d.OK = d.Title != "" || len(d.Media) > 0
}

func (d *Draft) applyPage(p *page) {
	d.Title = capRunes(firstNonEmpty(p.first("og:title", "twitter:title"), p.title), 300)
	d.Description = capRunes(p.first("og:description", "twitter:description", "description"), 1000)
	if s := p.first("og:site_name", "application-name"); s != "" {
		d.SiteName = capRunes(s, 100)
	}
	if a := p.first("author", "article:author", "twitter:creator"); a != "" && !strings.Contains(a, "://") {
		d.Author = capRunes(a, 100)
	}
	ws, hs := p.meta["og:image:width"], p.meta["og:image:height"]
	seen := map[string]bool{}
	var imgs []Media
	add := func(keys []string, withSize bool) {
		for _, k := range keys {
			for i, v := range p.meta[k] {
				u := p.abs(v)
				// Pages often list one picture twice, as og:image and
				// :secure_url or in two crops of the same file: one per path.
				k := u
				if pu, err := url.Parse(u); err == nil {
					k = pu.Host + pu.Path
				}
				if u == "" || seen[k] || len(imgs) >= maxMedia {
					continue
				}
				seen[k] = true
				m := Media{Kind: "image", URL: u}
				if withSize && i < len(ws) && i < len(hs) {
					m.W, m.H = atoi(ws[i]), atoi(hs[i])
				}
				imgs = append(imgs, m)
			}
			if len(imgs) > 0 {
				return
			}
		}
	}
	add([]string{"og:image", "og:image:url", "og:image:secure_url"}, true)
	add([]string{"twitter:image", "twitter:image:src"}, false)
	if v := videoFrom(p); v != "" {
		poster := ""
		if len(imgs) > 0 {
			poster = imgs[0].URL
		}
		d.Media = append(d.Media, Media{Kind: "video", URL: v, Poster: poster, W: atoi(p.first("og:video:width")), H: atoi(p.first("og:video:height"))})
		if len(imgs) > 0 {
			imgs = imgs[1:]
		}
	}
	d.Media = append(d.Media, imgs...)
	d.Icon = p.icon()
}

// videoFrom is the page's og:video when it is a file (mp4 or webm), not a
// player page.
func videoFrom(p *page) string {
	typ := strings.ToLower(p.first("og:video:type"))
	for _, k := range []string{"og:video:secure_url", "og:video:url", "og:video"} {
		u := p.abs(p.first(k))
		if u == "" {
			continue
		}
		path := strings.ToLower(u)
		if i := strings.IndexAny(path, "?#"); i >= 0 {
			path = path[:i]
		}
		if typ == "video/mp4" || typ == "video/webm" || (typ == "" && (strings.HasSuffix(path, ".mp4") || strings.HasSuffix(path, ".webm"))) {
			return u
		}
	}
	return ""
}

var xTitle = regexp.MustCompile(`^(.*?)\s*\(@([A-Za-z0-9_]{1,15})\) on X`)

func httpURL(s string) string {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(s) > MaxURL {
		return ""
	}
	return u.String()
}

func atoi(s string) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 0 || n > 100000 {
		return 0
	}
	return n
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}
