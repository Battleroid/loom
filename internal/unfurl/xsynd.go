package unfurl

// X's syndication endpoint: what X's own embed widget (platform.twitter.com)
// reads a post from. Unlike oEmbed and the status page's OpenGraph, it lists
// every photo and video of a post, with sizes and mp4 variants.
//
//	https://cdn.syndication.twimg.com/tweet-result?id=<id>&token=<token>&lang=en
//
// The token is derived from the id, as the widget does:
// ((id / 1e15) * π).toString(36) with every run of zeros and the point
// removed. (Checked Nov 2026: the endpoint answered any token, but the
// widget sends this one, so loom does too.)

import (
	"cmp"
	"context"
	"html"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// xToken is the syndication token for status id.
func xToken(id string) string {
	n, err := strconv.ParseFloat(id, 64)
	if err != nil {
		return ""
	}
	s := jsRadix36(n / 1e15 * math.Pi)
	var b strings.Builder
	for _, c := range s {
		if c != '0' && c != '.' {
			b.WriteRune(c)
		}
	}
	return b.String()
}

// jsRadix36 is JavaScript's Number.prototype.toString(36) for a finite,
// non-negative value below 2^53: V8's DoubleToRadixCString, which writes
// fraction digits only up to the double's own precision.
func jsRadix36(v float64) string {
	const chars = "0123456789abcdefghijklmnopqrstuvwxyz"
	const radix = 36
	integer := math.Floor(v)
	fraction := v - integer
	delta := math.Max(0.5*(math.Nextafter(v, math.Inf(1))-v), math.Nextafter(0, 1))
	var frac []byte
	if fraction >= delta {
		for {
			fraction *= radix
			delta *= radix
			digit := int(fraction)
			frac = append(frac, chars[digit])
			fraction -= float64(digit)
			if fraction > 0.5 || (fraction == 0.5 && digit&1 == 1) {
				if fraction+delta > 1 {
					// Round up, carrying through the digits written so far.
					for {
						if len(frac) == 0 {
							integer++
							break
						}
						last := frac[len(frac)-1]
						d := strings.IndexByte(chars, last)
						frac = frac[:len(frac)-1]
						if d+1 < radix {
							frac = append(frac, chars[d+1])
							break
						}
					}
					break
				}
			}
			if fraction < delta {
				break
			}
		}
	}
	var ip []byte
	for {
		r := math.Mod(integer, radix)
		ip = append(ip, chars[int(r)])
		integer = (integer - r) / radix
		if integer <= 0 {
			break
		}
	}
	slices.Reverse(ip)
	if len(frac) == 0 {
		return string(ip)
	}
	return string(ip) + "." + string(frac)
}

// xTweet is the part of a tweet-result loom reads.
type xTweet struct {
	Typename         string `json:"__typename"`
	Text             string `json:"text"`
	DisplayTextRange []int  `json:"display_text_range"`
	User             struct {
		Name       string `json:"name"`
		ScreenName string `json:"screen_name"`
		Avatar     string `json:"profile_image_url_https"`
	} `json:"user"`
	Entities struct {
		URLs []struct {
			URL         string `json:"url"`
			ExpandedURL string `json:"expanded_url"`
		} `json:"urls"`
		Media []struct {
			URL string `json:"url"`
		} `json:"media"`
	} `json:"entities"`
	MediaDetails []xMedia `json:"mediaDetails"`
	NoteTweet    *struct {
		ID string `json:"id"`
	} `json:"note_tweet"`
}

type xMedia struct {
	Type         string `json:"type"` // photo, video, animated_gif
	MediaURL     string `json:"media_url_https"`
	OriginalInfo struct {
		Width  int `json:"width"`
		Height int `json:"height"`
	} `json:"original_info"`
	VideoInfo struct {
		DurationMillis int `json:"duration_millis"`
		Variants       []struct {
			ContentType string `json:"content_type"`
			Bitrate     int    `json:"bitrate"`
			URL         string `json:"url"`
		} `json:"variants"`
	} `json:"video_info"`
}

// syndication reads the post from the syndication endpoint into d. false
// when it gave nothing usable (the caller falls back to oEmbed and
// OpenGraph).
func (f *Fetcher) syndication(ctx context.Context, t Target, d *Draft) bool {
	var tw xTweet
	u := "https://cdn.syndication.twimg.com/tweet-result?" + url.Values{"id": {t.ID}, "token": {xToken(t.ID)}, "lang": {"en"}}.Encode()
	if !f.getJSON(ctx, d, "x syndication", u, &tw) {
		return false
	}
	if tw.Typename != "" && tw.Typename != "Tweet" {
		d.tracef("x syndication: %s", capRunes(tw.Typename, 40))
		return false
	}
	d.Media = xMediaList(tw.MediaDetails, f.MaxVideo)
	d.Text = xText(tw)
	if tw.NoteTweet != nil {
		// A long post: the syndication text is cut at 280 characters.
		var o oembed
		if f.getJSON(ctx, d, "x oembed", "https://publish.twitter.com/oembed?url="+url.QueryEscape(t.URL)+"&omit_script=1&dnt=true", &o) {
			if s := tweetText(o.HTML); len(s) > len(d.Text) {
				d.Text = s
			}
		}
	}
	if name := cleanText(tw.User.Name); name != "" {
		d.Author = capRunes(name, 100)
	}
	if xUser.MatchString(tw.User.ScreenName) {
		d.AuthorURL = "https://x.com/" + tw.User.ScreenName
		if d.Author == "" {
			d.Author = tw.User.ScreenName
		}
	}
	if len(d.Media) == 0 {
		if av := httpURL(tw.User.Avatar); av != "" {
			d.Icon = av
		}
	}
	d.tracef("x syndication: %d media", len(d.Media))
	return d.Text != "" || len(d.Media) > 0
}

// xText is the post's text: its display range, with the trailing media
// link dropped, t.co links expanded and entities decoded.
func xText(tw xTweet) string {
	s := tw.Text
	if r := tw.DisplayTextRange; len(r) == 2 && r[0] >= 0 && r[0] <= r[1] {
		// The range counts code points.
		rs := []rune(s)
		if r[1] <= len(rs) {
			s = string(rs[r[0]:r[1]])
		}
	}
	for _, m := range tw.Entities.Media {
		if m.URL != "" {
			s = strings.ReplaceAll(s, m.URL, "")
		}
	}
	for _, u := range tw.Entities.URLs {
		if u.URL != "" && httpURL(u.ExpandedURL) != "" {
			s = strings.ReplaceAll(s, u.URL, u.ExpandedURL)
		}
	}
	return cleanText(html.UnescapeString(s))
}

// xMediaList turns a post's media into draft media, in order: photos at
// X's "large" size (2048 px; "medium" as the fallback), videos and GIFs as
// the best mp4 whose estimated size fits maxVideo, with the poster.
func xMediaList(ms []xMedia, maxVideo int64) []Media {
	var out []Media
	for _, m := range ms {
		if len(out) >= maxMedia {
			break
		}
		img := httpURL(m.MediaURL)
		if img == "" {
			continue
		}
		w, h := m.OriginalInfo.Width, m.OriginalInfo.Height
		switch m.Type {
		case "photo":
			out = append(out, Media{Kind: "image", URL: xSized(img, "large"), Alt: []string{xSized(img, "medium")}, W: w, H: h})
		case "video", "animated_gif":
			v := Media{Kind: "video", Poster: xSized(img, "large"), W: w, H: h}
			if vs := xVariants(m, maxVideo); len(vs) > 0 {
				v.URL, v.Alt = vs[0], vs[1:]
			}
			out = append(out, v)
		}
	}
	return out
}

// xSized is a pbs.twimg.com picture URL at one of X's named sizes.
func xSized(u, name string) string {
	pu, err := url.Parse(u)
	if err != nil || pu.Host != "pbs.twimg.com" {
		return u
	}
	ext := ""
	if i := strings.LastIndexByte(pu.Path, '.'); i > strings.LastIndexByte(pu.Path, '/') {
		ext, pu.Path = pu.Path[i+1:], pu.Path[:i]
	}
	q := url.Values{"name": {name}}
	if ext != "" {
		q.Set("format", ext)
	}
	pu.RawQuery = q.Encode()
	return pu.String()
}

// xVariants are a video's mp4 URLs, best first, starting at the largest
// whose bitrate × duration fits maxVideo (at most two: the second is a
// fallback). None when even the smallest would not fit.
func xVariants(m xMedia, maxVideo int64) []string {
	type variant struct {
		u    string
		rate int
	}
	var vs []variant
	for _, v := range m.VideoInfo.Variants {
		if v.ContentType == "video/mp4" {
			if u := httpURL(v.URL); u != "" {
				vs = append(vs, variant{u, v.Bitrate})
			}
		}
	}
	slices.SortStableFunc(vs, func(a, b variant) int { return cmp.Compare(b.rate, a.rate) })
	dur := float64(m.VideoInfo.DurationMillis) / 1000
	var out []string
	for _, v := range vs {
		// 10 % headroom for the container and audio over the video bitrate.
		est := int64(float64(v.rate) / 8 * dur * 1.1)
		if maxVideo > 0 && est > maxVideo {
			continue
		}
		out = append(out, v.u)
		if len(out) == 2 {
			break
		}
	}
	return out
}
