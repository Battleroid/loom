package unfurl

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/Battleroid/loom/internal/netguard"
)

// FixtureGetter serves canned responses from a directory instead of the
// network. It exists for tests and the e2e stack only (LOOM_UNFURL_FIXTURES);
// a URL with no fixture fails, so nothing ever leaks out to the internet.
//
// The directory holds index.json, a list of
//
//	{"prefix": "https://www.youtube.com/oembed?", "file": "yt.json", "type": "application/json", "status": 200}
//
// matched in order against the full request URL. status defaults to 200
// and type to one guessed from the file name. A status other than 2xx
// answers netguard.ErrBadStatus, as the real client does.
type FixtureGetter struct {
	dir     string
	entries []fixture
}

type fixture struct {
	Prefix string `json:"prefix"`
	File   string `json:"file"`
	Type   string `json:"type"`
	Status int    `json:"status"`
}

// LoadFixtures reads dir/index.json.
func LoadFixtures(dir string) (*FixtureGetter, error) {
	b, err := os.ReadFile(filepath.Join(dir, "index.json")) // #nosec G304 -- operator-supplied test directory
	if err != nil {
		return nil, fmt.Errorf("unfurl fixtures: %w", err)
	}
	g := &FixtureGetter{dir: dir}
	if err := json.Unmarshal(b, &g.entries); err != nil {
		return nil, fmt.Errorf("unfurl fixtures: index.json: %w", err)
	}
	for _, e := range g.entries {
		if e.Prefix == "" || (e.File == "" && e.Status < 300) || strings.Contains(e.File, "..") || filepath.IsAbs(e.File) {
			return nil, fmt.Errorf("unfurl fixtures: bad entry %+v", e)
		}
	}
	return g, nil
}

// Get answers r from the fixtures.
func (g *FixtureGetter) Get(_ context.Context, r netguard.Request) (*netguard.Response, error) {
	u, err := url.Parse(r.URL)
	if err != nil {
		return nil, err
	}
	if err := netguard.CheckURL(u); err != nil {
		return nil, err
	}
	for _, e := range g.entries {
		if !strings.HasPrefix(r.URL, e.Prefix) {
			continue
		}
		status := e.Status
		if status == 0 {
			status = 200
		}
		if status < 200 || status > 299 {
			return nil, fmt.Errorf("%w: %d", netguard.ErrBadStatus, status)
		}
		body, err := os.ReadFile(filepath.Join(g.dir, e.File)) // #nosec G304 -- checked above
		if err != nil {
			return nil, err
		}
		max := r.Max
		if max == 0 {
			max = netguard.MaxHTML
		}
		if int64(len(body)) > max {
			return nil, netguard.ErrTooLarge
		}
		typ := e.Type
		if typ == "" {
			typ = guessType(e.File)
		}
		return &netguard.Response{URL: u, Status: status, ContentType: typ, Body: body}, nil
	}
	return nil, fmt.Errorf("unfurl fixtures: no fixture for %s: %w", r.URL, netguard.ErrBlocked)
}

func guessType(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".json":
		return "application/json"
	case ".html", ".htm":
		return "text/html; charset=utf-8"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	case ".ico":
		return "image/x-icon"
	case ".mp4":
		return "video/mp4"
	}
	return "application/octet-stream"
}
