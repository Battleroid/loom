package unfurl

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/Battleroid/loom/internal/netguard"
)

// Check unfurls raw without storing anything and writes what each step
// returned: the classification, the provider trace, every media download
// (type, size, dimensions) and the resulting card with its remote URLs.
// loom-server unfurl-check runs it against the real network.
func Check(ctx context.Context, g Getter, metaToken string, maxVideo int64, raw string, w io.Writer) error {
	t, err := Classify(raw)
	if err != nil {
		return fmt.Errorf("%s: %w", raw, err)
	}
	_, _ = fmt.Fprintf(w, "== %s\nprovider %s, id %q, canonical %s\n", raw, t.Provider, t.ID, t.URL)
	ctx, cancel := context.WithTimeout(ctx, unfurlBudget)
	defer cancel()
	f := &Fetcher{Get: g, MetaToken: metaToken, MaxVideo: maxVideo}
	d := f.Fetch(ctx, t)
	probe := func(kind, u string, alts []string) {
		for _, src := range append([]string{u}, alts...) {
			req := netguard.Request{URL: src, Max: maxAssetImage}
			if kind == "video" {
				req = netguard.Request{URL: src, Max: maxVideo, Timeout: videoTimeout}
			}
			res, err := g.Get(ctx, req)
			if err != nil {
				d.tracef("%s %s: %s", kind, shortURL(src), errText(err))
				continue
			}
			mime := sniffImage(res.Body, kind == "icon")
			if kind == "video" {
				mime = sniffVideo(res.Body)
			}
			if mime == "" {
				d.tracef("%s %s: refused type %s", kind, shortURL(src), http.DetectContentType(res.Body))
				continue
			}
			wd, ht := imageSize(res.Body, mime)
			d.tracef("%s %s: %s, %d bytes, %dx%d", kind, shortURL(src), mime, len(res.Body), wd, ht)
			return
		}
	}
	for _, m := range d.Media {
		if m.URL != "" {
			probe(m.Kind, m.URL, m.Alt)
		}
		if m.Poster != "" {
			probe("image", m.Poster, nil)
		}
	}
	if d.Icon != "" {
		probe("icon", d.Icon, nil)
	}
	_, _ = fmt.Fprintf(w, "ok %v\n", d.OK)
	for _, line := range d.Trace {
		_, _ = fmt.Fprintf(w, "  - %s\n", line)
	}
	js, _ := json.MarshalIndent(d.Unfurl, "", "  ")
	_, _ = fmt.Fprintf(w, "%s\n\n", js)
	return nil
}
