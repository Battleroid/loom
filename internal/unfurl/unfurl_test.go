package unfurl

import (
	"context"
	"encoding/binary"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/Battleroid/loom/internal/netguard"
)

func TestClassify(t *testing.T) {
	cases := []struct {
		in                     string
		provider, id, url, key string
		start                  int
		short                  bool
	}{
		{in: "https://www.youtube.com/watch?v=dQw4w9WgXcQ", provider: YouTube, id: "dQw4w9WgXcQ", url: "https://www.youtube.com/watch?v=dQw4w9WgXcQ", key: "youtube:dQw4w9WgXcQ:0"},
		{in: "https://youtube.com/watch?feature=share&v=dQw4w9WgXcQ&t=1m30s", provider: YouTube, id: "dQw4w9WgXcQ", start: 90, url: "https://www.youtube.com/watch?v=dQw4w9WgXcQ&t=90"},
		{in: "https://m.youtube.com/watch?v=dQw4w9WgXcQ&t=43", provider: YouTube, id: "dQw4w9WgXcQ", start: 43},
		{in: "https://youtu.be/dQw4w9WgXcQ?t=42s", provider: YouTube, id: "dQw4w9WgXcQ", start: 42},
		{in: "https://youtu.be/dQw4w9WgXcQ?si=abc", provider: YouTube, id: "dQw4w9WgXcQ"},
		{in: "https://www.youtube.com/shorts/aqz-KE-bpKQ", provider: YouTube, id: "aqz-KE-bpKQ", short: true, url: "https://www.youtube.com/shorts/aqz-KE-bpKQ"},
		{in: "https://www.youtube.com/embed/dQw4w9WgXcQ?start=10", provider: YouTube, id: "dQw4w9WgXcQ", start: 10},
		{in: "https://www.youtube.com/live/dQw4w9WgXcQ", provider: YouTube, id: "dQw4w9WgXcQ"},
		{in: "https://www.youtube.com/watch?v=short", provider: Web},
		{in: "https://www.youtube.com/@NASA", provider: Web},
		{in: "https://x.com/NASA/status/2041707173428748594", provider: X, id: "2041707173428748594", url: "https://x.com/NASA/status/2041707173428748594", key: "x:2041707173428748594"},
		{in: "https://twitter.com/jack/status/20?s=20#frag", provider: X, id: "20", url: "https://x.com/jack/status/20"},
		{in: "https://mobile.twitter.com/NASA/status/123/photo/1", provider: X, id: "123", url: "https://x.com/NASA/status/123"},
		{in: "https://x.com/i/web/status/123456", provider: X, id: "123456", url: "https://x.com/i/status/123456"},
		{in: "https://x.com/NASA", provider: Web},
		{in: "https://x.com/NASA/status/abc", provider: Web},
		{in: "https://www.instagram.com/p/DUtJS9QEt0z/", provider: Instagram, id: "DUtJS9QEt0z", url: "https://www.instagram.com/p/DUtJS9QEt0z/", key: "instagram:DUtJS9QEt0z"},
		{in: "https://instagram.com/reel/C1a2b3c4d5e/?igsh=xyz", provider: Instagram, id: "C1a2b3c4d5e", url: "https://www.instagram.com/reel/C1a2b3c4d5e/"},
		{in: "https://www.instagram.com/reels/C1a2b3c4d5e/", provider: Instagram, id: "C1a2b3c4d5e"},
		{in: "https://www.instagram.com/tv/B7xYz12345/", provider: Instagram, id: "B7xYz12345"},
		{in: "https://www.instagram.com/nasa/p/DUtJS9QEt0z/", provider: Instagram, id: "DUtJS9QEt0z"},
		{in: "https://www.instagram.com/nasa/", provider: Web},
		{in: "HTTPS://Example.COM:443/a/b?q=1#x", provider: Web, url: "https://example.com/a/b?q=1", key: "web:https://example.com/a/b?q=1"},
		{in: "http://example.com", provider: Web, url: "http://example.com/"},
	}
	for _, c := range cases {
		got, err := Classify(c.in)
		if err != nil {
			t.Errorf("%s: %v", c.in, err)
			continue
		}
		if got.Provider != c.provider || (c.id != "" && got.ID != c.id) || got.Start != c.start || got.Short != c.short ||
			(c.url != "" && got.URL != c.url) || (c.key != "" && got.Key != c.key) {
			t.Errorf("%s: got %+v", c.in, got)
		}
	}
	for _, bad := range []string{"", "ftp://example.com/", "javascript:alert(1)", "example.com", "https://", "https://user:pw@example.com/", "mailto:a@b.c", "https://" + strings.Repeat("a", MaxURL)} {
		if _, err := Classify(bad); err == nil {
			t.Errorf("%q classified", bad)
		}
	}
}

func TestEmbeds(t *testing.T) {
	for in, want := range map[string]string{
		"https://youtu.be/dQw4w9WgXcQ?t=42":             "https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ?autoplay=1&rel=0&start=42",
		"https://x.com/NASA/status/2041707173428748594": "https://platform.twitter.com/embed/Tweet.html?id=2041707173428748594&dnt=true",
		"https://www.instagram.com/reel/C1a2b3c4d5e/":   "https://www.instagram.com/p/C1a2b3c4d5e/embed/",
	} {
		tg, _ := Classify(in)
		e := EmbedFor(tg)
		if e == nil || e.Src != want || e.Kind != "iframe" {
			t.Errorf("%s: %+v", in, e)
		}
	}
	tg, _ := Classify("https://www.youtube.com/shorts/aqz-KE-bpKQ")
	if e := EmbedFor(tg); e.Aspect >= 1 {
		t.Errorf("shorts aspect %v", e.Aspect)
	}
	tg, _ = Classify("https://example.com/")
	if EmbedFor(tg) != nil {
		t.Error("a web page got an embed")
	}
}

func fixtures(t *testing.T) *Fetcher {
	t.Helper()
	g, err := LoadFixtures("testdata/fixtures")
	if err != nil {
		t.Fatal(err)
	}
	return &Fetcher{Get: g}
}

func fetch(t *testing.T, f *Fetcher, raw string) *Draft {
	t.Helper()
	tg, err := Classify(raw)
	if err != nil {
		t.Fatal(err)
	}
	return f.Fetch(context.Background(), tg)
}

func TestYouTubeProvider(t *testing.T) {
	d := fetch(t, fixtures(t), "https://www.youtube.com/watch?v=dQw4w9WgXcQ")
	if !d.OK || d.Title != "Rick Astley - Never Gonna Give You Up (Official Video) (4K Remaster)" || d.Author != "Rick Astley" ||
		d.AuthorURL != "https://www.youtube.com/@RickAstleyYT" || d.SiteName != "YouTube" || d.Text != "" {
		t.Fatalf("%+v", d.Unfurl)
	}
	if len(d.Media) != 1 || !strings.HasSuffix(d.Media[0].URL, "/maxresdefault.jpg") || len(d.Media[0].Alt) == 0 || !strings.HasSuffix(d.Media[0].Alt[len(d.Media[0].Alt)-1], "/hqdefault.jpg") {
		t.Errorf("media %+v", d.Media)
	}
}

func TestXProvider(t *testing.T) {
	d := fetch(t, fixtures(t), "https://twitter.com/NASA/status/2041707173428748594?s=20")
	want := "Sky full of stars.\n\nFollowing a successful lunar flyby, the Artemis II astronauts captured this breathtaking photo of our galaxy, the Milky Way, on April 7, 2026."
	if !d.OK || d.Text != want {
		t.Fatalf("text %q (trace %v)", d.Text, d.Trace)
	}
	if d.Author != "NASA" || d.AuthorURL != "https://x.com/NASA" || d.SiteName != "X" {
		t.Errorf("%+v", d.Unfurl)
	}
	if len(d.Media) != 1 || !strings.HasPrefix(d.Media[0].URL, "https://pbs.twimg.com/media/HFWZ2DSXIAEAx-k?format=webp&name=large") || d.Media[0].W != 5955 {
		t.Errorf("media %+v", d.Media)
	}
	if d.Embed == nil || !strings.Contains(d.Embed.Src, "id=2041707173428748594") {
		t.Errorf("embed %+v", d.Embed)
	}
}

func TestTweetText(t *testing.T) {
	cases := map[string]string{
		`<blockquote class="twitter-tweet"><p lang="en" dir="ltr">just setting up my twttr</p>&mdash; jack (@jack) <a href="https://x.com/jack/status/20">March 21, 2006</a></blockquote>`: "just setting up my twttr",
		`<blockquote><p>A &amp; B<br>line two <a href="https://t.co/x">https://t.co/x</a> <a href="https://t.co/y">pic.x.com/abc</a></p>&mdash; z</blockquote>`:                            "A & B\nline two https://t.co/x",
		`<blockquote><p>&lt;script&gt;alert(1)&lt;/script&gt; <img src=x onerror=alert(1)> hi</p></blockquote>`:                                                                            "<script>alert(1)</script> hi",
		`<blockquote>no paragraph</blockquote>`: "",
	}
	for in, want := range cases {
		if got := tweetText(in); got != want {
			t.Errorf("%s:\n got %q\nwant %q", in, got, want)
		}
	}
}

func TestInstagramProvider(t *testing.T) {
	d := fetch(t, fixtures(t), "https://www.instagram.com/p/DUtJS9QEt0z/?igsh=abc")
	if !d.OK || d.Author != "NASA" || d.AuthorURL != "https://www.instagram.com/nasa/" || d.Title != "NASA on Instagram" {
		t.Fatalf("%+v %v", d.Unfurl, d.Trace)
	}
	if !strings.HasPrefix(d.Text, "Soar long, Crew-12 🚀\n\nA new crew is on their way") || !strings.HasSuffix(d.Text, "Feb. 13.\n\n#NASA #Space") ||
		strings.Contains(d.Text, "View all") || strings.HasPrefix(d.Text, "nasa") {
		t.Errorf("caption %q", d.Text)
	}
	// The embed page's uncropped image wins; the og:image crop is its fallback.
	if len(d.Media) != 1 || !strings.Contains(d.Media[0].URL, "full_1439.jpg") || len(d.Media[0].Alt) != 1 || !strings.Contains(d.Media[0].Alt[0], "crop_640") {
		t.Errorf("media %+v", d.Media)
	}
	if !strings.Contains(d.Icon, "avatar_150.jpg") {
		t.Errorf("icon %q", d.Icon)
	}
	if d.Embed == nil || d.Embed.Src != "https://www.instagram.com/p/DUtJS9QEt0z/embed/" {
		t.Errorf("embed %+v", d.Embed)
	}
}

func TestInstagramCaptionFromOpenGraph(t *testing.T) {
	for in, want := range map[string]string{
		`1,234 likes, 56 comments - nasa on February 13, 2026: "Soar long, Crew-12 🚀". `: "Soar long, Crew-12 🚀",
		`NASA on Instagram: "Hello: world"`:                                              "Hello: world",
		`NASA on Instagram: “curly quotes”`:                                              "curly quotes",
		`104M Followers, 95 Following, 5,030 Posts - See Instagram photos`:               "",
	} {
		if got := igCaption(in); got != want {
			t.Errorf("%q: got %q", in, got)
		}
	}
	if m := igAuthor.FindStringSubmatch("NASA (@nasa) • Instagram photos and videos"); m == nil || m[1] != "NASA" || m[2] != "nasa" {
		t.Errorf("author %v", m)
	}
}

func TestWebProvider(t *testing.T) {
	f := fixtures(t)
	d := fetch(t, f, "https://journal.example/field-notes")
	if !d.OK || d.Title != "Field notes: tide pools at dusk" || d.SiteName != "The Shoreline Journal" || d.Author != "R. Okafor" ||
		d.Description != "What lives in the pools the sea leaves behind, and how to look without disturbing it." || d.Embed != nil {
		t.Fatalf("%+v", d.Unfurl)
	}
	var urls []string
	for _, m := range d.Media {
		urls = append(urls, m.URL)
	}
	// Relative og:image resolved; the secure_url twin and the second crop of
	// photo.jpg are dropped; the SVG stays a URL here and is refused on download.
	want := []string{"https://journal.example/media/wide.png", "https://cdn.journal.example/photo.jpg?w=1200", "https://cdn.journal.example/evil.svg"}
	if strings.Join(urls, " ") != strings.Join(want, " ") {
		t.Errorf("media %v", urls)
	}
	if d.Media[0].W != 400 || d.Media[0].H != 210 {
		t.Errorf("size %+v", d.Media[0])
	}
	if d.Icon != "https://journal.example/icon-64.png" {
		t.Errorf("icon %q", d.Icon)
	}

	d = fetch(t, f, "https://plain.example/")
	if !d.OK || d.Title != "A page with only a title" || len(d.Media) != 0 || d.SiteName != "plain.example" || d.Icon != "https://plain.example/favicon.ico" {
		t.Errorf("plain %+v", d.Unfurl)
	}
	d = fetch(t, f, "https://picture.example/cat.jpg")
	if !d.OK || len(d.Media) != 1 || d.Media[0].URL != "https://picture.example/cat.jpg" {
		t.Errorf("direct image %+v", d.Unfurl)
	}
	// Nothing reachable: a card from the URL alone.
	d = fetch(t, f, "https://nowhere.example/blog/2026/the-long-walk-home.html")
	if d.OK || d.Title != "the long walk home" || d.SiteName != "nowhere.example" || len(d.Media) != 0 || len(d.Trace) == 0 {
		t.Errorf("unreachable %+v", d)
	}
	d = fetch(t, f, "https://x.com/someone/status/999")
	if d.OK || d.Title != "Post on X" || d.Embed == nil {
		t.Errorf("unreachable x %+v", d.Unfurl)
	}
}

func TestPageParsingIsSafe(t *testing.T) {
	p := parsePage([]byte(`<html><head><title>a<b>c</b></title><meta property="OG:Title" content="  spaced
	out\u0007 "><base href="https://cdn.example/sub/"><meta property="og:image" content="pic.png"><meta property="og:image" content="javascript:alert(1)"></head>`), mustURL("https://example.com/x"))
	if got := p.first("og:title"); got != "spaced\nout\\u0007" {
		t.Errorf("og:title %q", got)
	}
	if got := p.abs(p.meta["og:image"][0]); got != "https://cdn.example/sub/pic.png" {
		t.Errorf("base %q", got)
	}
	if got := p.abs(p.meta["og:image"][1]); got != "" {
		t.Errorf("javascript URL kept: %q", got)
	}
	if got := cleanText("a\x00b\u200b c\r\n\n\n\nd"); got != "ab c\n\nd" {
		t.Errorf("cleanText %q", got)
	}
}

func TestSniff(t *testing.T) {
	jpg, _ := os.ReadFile("testdata/fixtures/photo.jpg")
	png, _ := os.ReadFile("testdata/fixtures/wide.png")
	svg, _ := os.ReadFile("testdata/fixtures/evil.svg")
	if m := sniffImage(jpg, false); m != "image/jpeg" {
		t.Errorf("jpg %q", m)
	}
	if w, h := imageSize(jpg, "image/jpeg"); w != 600 || h != 400 {
		t.Errorf("jpg size %dx%d", w, h)
	}
	if w, h := imageSize(png, "image/png"); w != 400 || h != 210 {
		t.Errorf("png size %dx%d", w, h)
	}
	for _, bad := range [][]byte{svg, []byte("<html><script>alert(1)</script>"), []byte("GIF")} {
		if m := sniffImage(bad, true); m != "" {
			t.Errorf("%q sniffed as %s", bad, m)
		}
	}
	ico := append([]byte{0, 0, 1, 0, 1, 0}, make([]byte, 40)...)
	if sniffImage(ico, false) != "" || sniffImage(ico, true) != "image/x-icon" {
		t.Error("ico accepted outside icons, or refused as an icon")
	}
	mp4 := append([]byte{0, 0, 0, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0, 0, 2, 0}, make([]byte, 16)...)
	if sniffVideo(mp4) != "video/mp4" || sniffVideo(jpg) != "" || sniffVideo([]byte("<html>")) != "" {
		t.Error("video sniffing")
	}
	webm := []byte{0x1a, 0x45, 0xdf, 0xa3, 0x9f, 0x42, 0x86, 0x81, 0x01, 0x42, 0xf7, 0x81, 0x01, 0x42, 0xf2, 0x81, 0x04, 0x42, 0xf3, 0x81, 0x08, 0x42, 0x82, 0x84, 'w', 'e', 'b', 'm'}
	if m := sniffVideo(webm); m != "video/webm" {
		t.Errorf("webm %q", m)
	}
}

func webpHeader(chunk string, payload []byte) []byte {
	b := []byte("RIFF\x00\x00\x00\x00WEBP" + chunk)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(payload)))
	b = append(b, payload...)
	return append(b, make([]byte, 16)...)
}

func TestWebPSize(t *testing.T) {
	vp8 := []byte{0x30, 0x01, 0x00, 0x9d, 0x01, 0x2a, 0x00, 0x08, 0x55, 0x05} // 2048 x 1365
	if w, h := webpSize(webpHeader("VP8 ", vp8)); w != 2048 || h != 1365 {
		t.Errorf("VP8 %dx%d", w, h)
	}
	v := uint32(640-1) | uint32(480-1)<<14
	vp8l := append([]byte{0x2f}, binary.LittleEndian.AppendUint32(nil, v)...)
	if w, h := webpSize(webpHeader("VP8L", vp8l)); w != 640 || h != 480 {
		t.Errorf("VP8L %dx%d", w, h)
	}
	vp8x := []byte{0, 0, 0, 0, 0xff, 0x0f, 0x00, 0x7f, 0x02, 0x00} // 4096 x 640
	if w, h := webpSize(webpHeader("VP8X", vp8x)); w != 4096 || h != 640 {
		t.Errorf("VP8X %dx%d", w, h)
	}
	if sniffImage(webpHeader("VP8 ", vp8), false) != "image/webp" {
		t.Error("webp not sniffed")
	}
	if w, h := webpSize([]byte("RIFF....WEBPjunk")); w != 0 || h != 0 {
		t.Error("garbage webp")
	}
}

func TestFixturesFailClosed(t *testing.T) {
	f := fixtures(t)
	for _, u := range []string{"https://example.com/", "http://127.0.0.1/", "ftp://x/"} {
		if _, err := f.Get.Get(context.Background(), netguardReq(u)); err == nil {
			t.Errorf("%s answered", u)
		}
	}
	if _, err := LoadFixtures(t.TempDir()); err == nil {
		t.Error("empty dir loaded")
	}
}

func netguardReq(u string) netguard.Request { return netguard.Request{URL: u} }

func mustURL(s string) *url.URL {
	u, err := url.Parse(s)
	if err != nil {
		panic(err)
	}
	return u
}

// leaky fails every request with the error net/http gives, which carries the request URL.
type leaky struct{}

func (leaky) Get(_ context.Context, r netguard.Request) (*netguard.Response, error) {
	return nil, &url.Error{Op: "Get", URL: r.URL, Err: context.DeadlineExceeded}
}

func TestTracesNeverCarryTheToken(t *testing.T) {
	f := &Fetcher{Get: leaky{}, MetaToken: "SECRET-TOKEN-123"}
	d := fetch(t, f, "https://www.instagram.com/p/DUtJS9QEt0z/")
	if len(d.Trace) == 0 {
		t.Fatal("no trace")
	}
	for _, line := range d.Trace {
		if strings.Contains(line, "SECRET") || strings.Contains(line, "access_token") {
			t.Errorf("trace leaks the token: %s", line)
		}
	}
	if !strings.Contains(strings.Join(d.Trace, "\n"), "graph.facebook.com") {
		t.Errorf("trace lost the host: %v", d.Trace)
	}
}
