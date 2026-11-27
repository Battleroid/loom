package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/Battleroid/loom/internal/config"
	"github.com/Battleroid/loom/internal/netguard"
	"github.com/Battleroid/loom/internal/unfurl"
)

// unfurlCheck: unfurl-check URL... prints what each provider returns for
// each URL, fetched live through netguard and stored nowhere. It reads only
// LOOM_META_TOKEN (or _FILE), LOOM_MAX_UNFURL_VIDEO and
// LOOM_UNFURL_FIXTURES, so it runs without the server's secrets.
func unfurlCheck(args []string, stdout io.Writer, getenv func(string) string) error {
	if len(args) == 0 {
		return usageError{"unfurl-check needs at least one URL"}
	}
	token := getenv("LOOM_META_TOKEN")
	if f := strings.TrimSpace(getenv("LOOM_META_TOKEN_FILE")); f != "" && token == "" {
		b, err := os.ReadFile(f) // #nosec G304 -- operator-supplied path
		if err != nil {
			return fmt.Errorf("LOOM_META_TOKEN_FILE: %w", err)
		}
		token = strings.TrimSpace(string(b))
	}
	maxVideo := int64(25 << 20)
	if v := strings.TrimSpace(getenv("LOOM_MAX_UNFURL_VIDEO")); v != "" {
		n, err := config.ParseSize(v)
		if err != nil || n <= 0 {
			return fmt.Errorf("LOOM_MAX_UNFURL_VIDEO must be a size such as 25MiB")
		}
		maxVideo = n
	}
	var g unfurl.Getter = netguard.New(netguard.Options{})
	if dir := strings.TrimSpace(getenv("LOOM_UNFURL_FIXTURES")); dir != "" {
		fg, err := unfurl.LoadFixtures(dir)
		if err != nil {
			return err
		}
		g = fg
	}
	_, _ = fmt.Fprintf(stdout, "meta token: %v, max video: %d bytes\n\n", token != "", maxVideo)
	var failed []string
	for _, u := range args {
		if err := unfurl.Check(context.Background(), g, token, maxVideo, u, stdout); err != nil {
			_, _ = fmt.Fprintf(stdout, "== %s\nerror: %v\n\n", u, err)
			failed = append(failed, u)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("%d of %d URLs could not be checked", len(failed), len(args))
	}
	return nil
}
