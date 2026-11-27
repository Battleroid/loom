package web

import "strings"

// EmbedFrameSources are the only hosts link embeds may frame (M5).
var EmbedFrameSources = []string{
	"https://www.youtube-nocookie.com",
	"https://platform.twitter.com",
	"https://www.instagram.com",
}

// NewCSP builds the one policy every page gets (docs/contracts.md, "CSP").
// Scripts and styles come only from the app's own /static/ path, so files
// people upload to the same origin can never run as script or style.
// wsOrigin is the WebSocket origin of the public URL (wss://host).
func NewCSP(origin, wsOrigin string) string {
	return strings.Join([]string{
		"default-src 'none'",
		"script-src " + origin + "/static/",
		"style-src " + origin + "/static/",
		"img-src 'self' data: blob:",
		"media-src 'self' blob:",
		"font-src 'self'",
		"connect-src 'self' " + wsOrigin,
		"frame-src " + strings.Join(EmbedFrameSources, " "),
		"form-action 'self'",
		"base-uri 'none'",
		"frame-ancestors 'none'",
	}, "; ")
}
