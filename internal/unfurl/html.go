package unfurl

import (
	"bytes"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// page is what loom reads from an HTML document's head: meta tags, the
// title and icon links. Everything else is ignored.
type page struct {
	meta  map[string][]string // lower-case property or name -> contents, in document order
	title string
	icons []iconLink
	base  *url.URL
}

type iconLink struct {
	href  string
	rel   string
	sizes int // the largest edge in "sizes", 0 if unknown
}

func (p *page) first(keys ...string) string {
	for _, k := range keys {
		for _, v := range p.meta[k] {
			if v = cleanText(v); v != "" {
				return v
			}
		}
	}
	return ""
}

// abs resolves ref against the page, allowing only http(s) results.
func (p *page) abs(ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" || p.base == nil {
		return ""
	}
	u, err := p.base.Parse(ref)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(u.String()) > MaxURL {
		return ""
	}
	return u.String()
}

// parsePage tokenizes body (at most MaxHTML bytes, already capped by the
// fetch). It never builds a DOM and never runs anything.
func parsePage(body []byte, base *url.URL) *page {
	p := &page{meta: map[string][]string{}, base: base}
	z := html.NewTokenizer(bytes.NewReader(body))
	inTitle, inSVG := false, 0
	var title strings.Builder
	for {
		tt := z.Next()
		switch tt {
		case html.ErrorToken:
			p.title = cleanText(title.String())
			return p
		case html.TextToken:
			if inTitle && title.Len() < 2048 {
				title.Write(z.Text())
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			switch atom.Lookup(name) {
			case atom.Title:
				inTitle = false
			case atom.Svg:
				if inSVG > 0 {
					inSVG--
				}
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			name, hasAttr := z.TagName()
			a := atom.Lookup(name)
			if a == atom.Svg && tt == html.StartTagToken {
				inSVG++
			}
			if inSVG > 0 {
				continue
			}
			attrs := map[string]string{}
			for hasAttr {
				var k, v []byte
				k, v, hasAttr = z.TagAttr()
				ks := string(k)
				if _, dup := attrs[ks]; !dup {
					attrs[ks] = string(v)
				}
			}
			switch a {
			case atom.Title:
				if title.Len() == 0 && tt == html.StartTagToken {
					inTitle = true
				}
			case atom.Meta:
				key := strings.ToLower(strings.TrimSpace(attrs["property"]))
				if key == "" {
					key = strings.ToLower(strings.TrimSpace(attrs["name"]))
				}
				if key == "" || len(p.meta[key]) >= 8 {
					continue
				}
				p.meta[key] = append(p.meta[key], attrs["content"])
			case atom.Link:
				rel := strings.ToLower(attrs["rel"])
				if strings.Contains(rel, "icon") {
					p.icons = append(p.icons, iconLink{href: attrs["href"], rel: rel, sizes: largestSize(attrs["sizes"])})
				}
			case atom.Base:
				if h := attrs["href"]; h != "" && base != nil {
					if u, err := base.Parse(h); err == nil {
						p.base = u
					}
				}
			}
		}
	}
}

func largestSize(s string) int {
	best := 0
	for _, f := range strings.Fields(strings.ToLower(s)) {
		w, _, ok := strings.Cut(f, "x")
		if n, err := strconv.Atoi(w); ok && err == nil && n > best {
			best = n
		}
	}
	return best
}

// icon picks the page's best icon: the largest sized icon up to 256 px,
// then an apple-touch-icon, then any icon, then /favicon.ico.
func (p *page) icon() string {
	var best iconLink
	score := func(l iconLink) int {
		s := 0
		switch {
		case l.sizes >= 32 && l.sizes <= 256:
			s = 1000 + l.sizes
		case strings.Contains(l.rel, "apple-touch-icon"):
			s = 900
		case l.sizes > 256:
			s = 500
		default:
			s = 100 + l.sizes
		}
		if strings.HasSuffix(strings.ToLower(l.href), ".svg") {
			s = -1 // loom never re-hosts SVG
		}
		return s
	}
	bs := -1
	for _, l := range p.icons {
		if s := score(l); s > bs && p.abs(l.href) != "" {
			best, bs = l, s
		}
	}
	if bs > 0 {
		return p.abs(best.href)
	}
	return p.abs("/favicon.ico")
}

var spaceRun = regexp.MustCompile(`[ \t\f\v\x{00a0}]+`)

// cleanText makes s safe plain text: valid UTF-8, no control characters,
// collapsed spaces, at most three newlines in a row, trimmed and capped.
func cleanText(s string) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.Map(func(r rune) rune {
		if r == '\r' {
			return -1
		}
		if r < 0x20 && r != '\n' && r != '\t' || r == 0x7f || (r >= 0x80 && r < 0xa0) || r == 0x200b || r == 0xfeff {
			return -1
		}
		return r
	}, s)
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	blank := 0
	for _, l := range lines {
		l = strings.TrimSpace(spaceRun.ReplaceAllString(l, " "))
		if l == "" {
			blank++
			if blank > 1 {
				continue
			}
		} else {
			blank = 0
		}
		out = append(out, l)
	}
	s = strings.TrimSpace(strings.Join(out, "\n"))
	return capRunes(s, 5000)
}

func capRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:n-1])) + "…"
}

// hasClass reports whether n has class c.
func hasClass(n *html.Node, c string) bool {
	for _, a := range n.Attr {
		if a.Key == "class" {
			for _, f := range strings.Fields(a.Val) {
				if f == c {
					return true
				}
			}
		}
	}
	return false
}

func attr(n *html.Node, k string) string {
	for _, a := range n.Attr {
		if a.Key == k {
			return a.Val
		}
	}
	return ""
}

// find returns the first element under n (depth first) that match accepts.
func find(n *html.Node, match func(*html.Node) bool) *html.Node {
	if n.Type == html.ElementNode && match(n) {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if f := find(c, match); f != nil {
			return f
		}
	}
	return nil
}

// textOf renders n as plain text: text nodes as they are, <br> and block
// ends as newlines. skip drops whole subtrees (media links, usernames).
func textOf(n *html.Node, skip func(*html.Node) bool) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		switch n.Type {
		case html.TextNode:
			b.WriteString(n.Data)
			return
		case html.ElementNode:
			if skip != nil && skip(n) {
				return
			}
			switch n.DataAtom {
			case atom.Br:
				b.WriteString("\n")
				return
			case atom.Script, atom.Style, atom.Template, atom.Noscript, atom.Svg:
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
		if n.Type == html.ElementNode && (n.DataAtom == atom.P || n.DataAtom == atom.Div) {
			b.WriteString("\n")
		}
	}
	walk(n)
	return cleanText(b.String())
}

func parseFragment(s string) *html.Node {
	ctx := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	nodes, err := html.ParseFragment(strings.NewReader(s), ctx)
	if err != nil {
		return nil
	}
	root := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	for _, n := range nodes {
		root.AppendChild(n)
	}
	return root
}

var picLink = regexp.MustCompile(`^(?:https?://)?pic\.(?:twitter|x)\.com/`)

// tweetText reads the post text from X's oEmbed blockquote: the first <p>,
// with <br> as newlines and the trailing pic.twitter.com media links dropped.
func tweetText(oembedHTML string) string {
	root := parseFragment(oembedHTML)
	if root == nil {
		return ""
	}
	p := find(root, func(n *html.Node) bool { return n.DataAtom == atom.P })
	if p == nil {
		return ""
	}
	return textOf(p, func(n *html.Node) bool {
		if n.DataAtom != atom.A {
			return false
		}
		return picLink.MatchString(strings.TrimSpace(textOf(n, nil)))
	})
}

// igEmbed is what loom reads from Instagram's /embed/captioned/ page.
type igEmbed struct {
	caption  string
	username string
	image    string
	avatar   string
	video    bool
}

func parseInstagramEmbed(body []byte) igEmbed {
	var out igEmbed
	doc, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return out
	}
	if c := find(doc, func(n *html.Node) bool { return n.DataAtom == atom.Div && hasClass(n, "Caption") }); c != nil {
		if u := find(c, func(n *html.Node) bool { return n.DataAtom == atom.A && hasClass(n, "CaptionUsername") }); u != nil {
			out.username = textOf(u, nil)
		}
		out.caption = textOf(c, func(n *html.Node) bool {
			return hasClass(n, "CaptionUsername") || hasClass(n, "CaptionComments")
		})
	}
	if out.username == "" {
		if u := find(doc, func(n *html.Node) bool { return hasClass(n, "UsernameText") }); u != nil {
			out.username = textOf(u, nil)
		}
	}
	if img := find(doc, func(n *html.Node) bool { return n.DataAtom == atom.Img && hasClass(n, "EmbeddedMediaImage") }); img != nil {
		out.image = attr(img, "src")
	}
	if av := find(doc, func(n *html.Node) bool { return n.DataAtom == atom.A && hasClass(n, "Avatar") }); av != nil {
		if img := find(av, func(n *html.Node) bool { return n.DataAtom == atom.Img }); img != nil {
			out.avatar = attr(img, "src")
		}
	}
	if m := find(doc, func(n *html.Node) bool { return attr(n, "data-media-type") != "" }); m != nil {
		out.video = attr(m, "data-media-type") == "GraphVideo"
	}
	return out
}

var (
	igQuoted = regexp.MustCompile(`(?s)^.*?:\s*["“](.*)["”]\.?\s*$`)
	igAuthor = regexp.MustCompile(`^(.*?)\s*\(@([A-Za-z0-9._]{1,30})\)`)
)

// igCaption pulls the caption out of Instagram's OpenGraph text:
// `12 likes, 3 comments - nasa on May 1, 2026: "Caption".` or
// `NASA on Instagram: "Caption"`.
func igCaption(s string) string {
	if m := igQuoted.FindStringSubmatch(s); m != nil {
		return cleanText(m[1])
	}
	return ""
}
