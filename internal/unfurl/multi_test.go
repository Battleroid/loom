package unfurl

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// Generated with node: ((Number(id) / 1e15) * Math.PI).toString(36), then
// the token with /(0+|\.)/g removed.
func TestXToken(t *testing.T) {
	for _, c := range []struct{ id, token, radix string }{
		{"2125342179216261600", "55gyjco9ref", "55g.yjco9ref"},
		{"2125653121208656145", "55hxpcqbymr", "55h.xpcqbymr"},
		{"2041707173428748594", "4y67n31yk3a", "4y6.7n31yk3a"},
		{"20", "6dq1a2xwd93", "0.000000006dq1a2xwd93"},
		{"1", "bhi2ay3f28n", "0.000000000bhi2ay3f28n"},
		{"1234567890123456789", "2zqic77uqyk", "2zq.ic77uqyk"},
		{"9223372036854775807", "mcw2svce2ao", "mcw.2svce2ao"},
		{"1279408239935918083", "33ndnv8i4ae", "33n.dnv8i4ae"},
	} {
		var n float64
		_ = json.Unmarshal([]byte(c.id), &n)
		if got := jsRadix36(n / 1e15 * 3.141592653589793); got != c.radix {
			t.Errorf("%s: radix %q, want %q", c.id, got, c.radix)
		}
		if got := xToken(c.id); got != c.token {
			t.Errorf("%s: token %q, want %q", c.id, got, c.token)
		}
	}
	for v, want := range map[float64]string{0: "0", 35: "z", 36: "10", 0.5: "0.i", 1295.25: "zz.9"} {
		if got := jsRadix36(v); got != want {
			t.Errorf("%v: %q, want %q", v, got, want)
		}
	}
}

func TestXSyndicationPhotos(t *testing.T) {
	d := fetch(t, fixtures(t), "https://x.com/SpaceX/status/2125342179216261600")
	if !d.OK || d.Text != "Falcon 9 launches USSF-266 to orbit from pad 4E in California" || d.Author != "SpaceX" || d.AuthorURL != "https://x.com/SpaceX" || d.Title != "SpaceX on X" {
		t.Fatalf("%+v %v", d.Unfurl, d.Trace)
	}
	if len(d.Media) != 4 {
		t.Fatalf("media %+v", d.Media)
	}
	ids := []string{"HX67SAcWYAACwJm", "HX67W62WcAAdueb", "HX67YR9W8AAC6fA", "HX67aRzWkAAbWIk"}
	for i, m := range d.Media {
		if m.Kind != "image" || m.URL != "https://pbs.twimg.com/media/"+ids[i]+"?format=jpg&name=large" || len(m.Alt) != 1 || !strings.HasSuffix(m.Alt[0], "name=medium") || m.W == 0 || m.H == 0 {
			t.Errorf("media %d: %+v", i, m)
		}
	}
	// No oEmbed and no status page when the syndication answer is complete.
	for _, l := range d.Trace {
		if strings.Contains(l, "oembed") || strings.Contains(l, "opengraph") {
			t.Errorf("extra fetch: %s", l)
		}
	}
}

func TestXSyndicationFallsBackToOpenGraph(t *testing.T) {
	// No syndication fixture for this post: oEmbed text and og:image, as before.
	d := fetch(t, fixtures(t), "https://x.com/NASA/status/2041707173428748594")
	if !d.OK || len(d.Media) != 1 || !strings.HasPrefix(d.Text, "Sky full of stars.") || !strings.Contains(strings.Join(d.Trace, "\n"), "x syndication: ") {
		t.Fatalf("%+v %v", d.Unfurl, d.Trace)
	}
}

func TestXSyndicationVideos(t *testing.T) {
	b, err := os.ReadFile("testdata/fixtures/x-synd-video.json")
	if err != nil {
		t.Fatal(err)
	}
	var tw xTweet
	if err := json.Unmarshal(b, &tw); err != nil {
		t.Fatal(err)
	}
	if got := xText(tw); got != "A whole new look at Dimorphos & Didymos" {
		t.Errorf("text %q", got)
	}
	if tw.NoteTweet == nil {
		t.Error("note_tweet not read")
	}
	ms := xMediaList(tw.MediaDetails, 25<<20)
	if len(ms) != 4 || ms[0].Kind != "video" || ms[2].Kind != "image" || ms[3].Kind != "video" {
		t.Fatalf("media %+v", ms)
	}
	// 10.4 Mb/s for 17 s fits 25 MiB; the next one down is the fallback.
	if !strings.Contains(ms[0].URL, "/1080x1440/") || len(ms[0].Alt) != 1 || !strings.Contains(ms[0].Alt[0], "/720x960/") ||
		!strings.Contains(ms[0].Poster, "amplify_video_thumb") || ms[0].W != 1080 || ms[0].H != 1440 {
		t.Errorf("video %+v", ms[0])
	}
	// With 2 MiB only the 632 kb/s variant fits; with 1 MiB none does.
	if ms := xMediaList(tw.MediaDetails, 2<<20); !strings.Contains(ms[0].URL, "/320x426/") || len(ms[0].Alt) != 0 {
		t.Errorf("2 MiB: %+v", ms[0])
	}
	if ms := xMediaList(tw.MediaDetails, 1<<20); ms[0].URL != "" || ms[0].Poster == "" {
		t.Errorf("1 MiB: %+v", ms[0])
	}
}

func TestInstagramSidecar(t *testing.T) {
	d := fetch(t, fixtures(t), "https://www.instagram.com/p/DLoomSide6x/")
	if !d.OK || d.Text != "Six frames from the pad" || d.Author != "nasa" {
		t.Fatalf("%+v %v", d.Unfurl, d.Trace)
	}
	if len(d.Media) != 6 {
		t.Fatalf("media %+v", d.Media)
	}
	for i, m := range d.Media {
		want := "side_" + string(rune('1'+i)) + "_1080.jpg"
		src := m.URL
		if i == 2 {
			// A video child without video_url: its poster only.
			if m.Kind != "video" || m.URL != "" {
				t.Errorf("media 3: %+v", m)
			}
			src = m.Poster
		} else if m.Kind != "image" || len(m.Alt) == 0 || !strings.Contains(m.Alt[0], "_full.jpg") {
			t.Errorf("media %d: %+v", i, m)
		}
		if !strings.Contains(src, want) || m.W != 1080 || m.H != 1080 {
			t.Errorf("media %d: %+v", i, m)
		}
	}
}

func TestInstagramContextJSON(t *testing.T) {
	if igContextMedia([]byte(`<p>"contextJSON": not json</p>`)) != nil {
		t.Error("junk parsed")
	}
	// A single video: its mp4 and poster.
	inner, _ := json.Marshal(map[string]any{"gql_data": map[string]any{"shortcode_media": map[string]any{
		"__typename": "GraphVideo", "is_video": true, "display_url": "https://cdn.example/p.jpg", "video_url": "https://cdn.example/v.mp4",
		"dimensions": map[string]int{"width": 720, "height": 1280},
	}}})
	outer, _ := json.Marshal(map[string]string{"contextJSON": string(inner)})
	ms := igContextMedia(append([]byte(`<p>"contextJSON": first a mention</p><script>`), outer...))
	if len(ms) != 1 || ms[0].Kind != "video" || ms[0].URL != "https://cdn.example/v.mp4" || ms[0].Poster != "https://cdn.example/p.jpg" || ms[0].W != 720 {
		t.Errorf("%+v", ms)
	}
}
