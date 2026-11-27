package web

import (
	"net/http"
	"strings"
)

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

// RawContentCSP is the policy for bytes loom serves on behalf of someone
// else: uploads (M4, /m/*) and re-hosted link-preview media (M5, /u/*).
// sandbox gives the response an opaque origin, so even a file that slipped
// past sniffing could not run script or read cookies.
const RawContentCSP = "sandbox; default-src 'none'; img-src 'self' data:; media-src 'self'; style-src 'unsafe-inline'"

// SetRawHeaders applies the isolation headers for that content: the
// sandbox policy, no sniffing, same-origin embedding only, no indexing and
// no referrer. It drops the page-only Cross-Origin-Opener-Policy.
func SetRawHeaders(h http.Header) {
	h.Set("Content-Security-Policy", RawContentCSP)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("X-Robots-Tag", "noindex")
	h.Set("Referrer-Policy", "no-referrer")
	h.Del("Cross-Origin-Opener-Policy")
}
