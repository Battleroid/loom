package unfurl

// Instagram's /p/{code}/embed/captioned/ page carries the post as JSON for
// its own script: a "contextJSON" string (JSON inside a JSON string) whose
// gql_data.shortcode_media is the post. A carousel (GraphSidecar) lists
// every picture and video under edge_sidecar_to_children; a single video
// (GraphVideo) has its mp4 in video_url. No token needed (checked Nov 2026).

import (
	"bytes"
	"encoding/json"
)

type igNode struct {
	Typename         string `json:"__typename"`
	IsVideo          bool   `json:"is_video"`
	DisplayURL       string `json:"display_url"`
	VideoURL         string `json:"video_url"`
	DisplayResources []struct {
		Src    string `json:"src"`
		Width  int    `json:"config_width"`
		Height int    `json:"config_height"`
	} `json:"display_resources"`
	Dimensions struct {
		Width  int `json:"width"`
		Height int `json:"height"`
	} `json:"dimensions"`
	Children *struct {
		Edges []struct {
			Node igNode `json:"node"`
		} `json:"edges"`
	} `json:"edge_sidecar_to_children"`
}

// igContextMedia reads the post's pictures and videos from the embed page,
// in order (remote URLs, as a draft holds them). nil when the page has no
// contextJSON or it does not parse.
func igContextMedia(body []byte) []Media {
	key := []byte(`"contextJSON":`)
	var m *igNode
	for rest := body; m == nil; {
		i := bytes.Index(rest, key)
		if i < 0 {
			return nil
		}
		rest = rest[i+len(key):]
		var inner string
		if err := json.NewDecoder(bytes.NewReader(rest)).Decode(&inner); err != nil {
			continue
		}
		var ctx struct {
			GQL struct {
				Media *igNode `json:"shortcode_media"`
			} `json:"gql_data"`
		}
		if json.Unmarshal([]byte(inner), &ctx) == nil {
			m = ctx.GQL.Media
		}
	}
	nodes := []igNode{*m}
	if m.Children != nil && len(m.Children.Edges) > 0 {
		nodes = nodes[:0]
		for _, e := range m.Children.Edges {
			nodes = append(nodes, e.Node)
		}
	}
	var out []Media
	for _, n := range nodes {
		if len(out) >= maxMedia {
			break
		}
		img, w, h := n.picture()
		if img == "" {
			continue
		}
		var alt []string
		if full := httpURL(n.DisplayURL); full != "" && full != img {
			alt = []string{full}
		}
		if n.IsVideo {
			out = append(out, Media{Kind: "video", URL: httpURL(n.VideoURL), Poster: img, W: w, H: h})
			continue
		}
		out = append(out, Media{Kind: "image", URL: img, Alt: alt, W: w, H: h})
	}
	return out
}

// picture is the node's largest rendition at most 1080 px wide (Instagram's
// own feed size; the original can be 4096 px and several MB), else
// display_url.
func (n igNode) picture() (string, int, int) {
	best, bw, bh := "", 0, 0
	for _, r := range n.DisplayResources {
		if u := httpURL(r.Src); u != "" && r.Width <= 1080 && r.Width > bw {
			best, bw, bh = u, r.Width, r.Height
		}
	}
	if best != "" {
		return best, bw, bh
	}
	return httpURL(n.DisplayURL), n.Dimensions.Width, n.Dimensions.Height
}
