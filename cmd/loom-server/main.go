// Command loom-server runs loom: `serve` (the default), the admin CLI
// (`admin create-user`) and `healthcheck` for the Docker HEALTHCHECK.
// Configuration is in the environment (docs/configuration.md).
package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/Battleroid/loom/internal/version"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Battleroid/loom/internal/app"
	"github.com/Battleroid/loom/internal/config"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr, os.Getenv))
}

const usage = `usage:
  loom-server [serve]
  loom-server admin create-user --username U [--email E] [--admin] [--keep-password] --password-stdin
  loom-server admin reset-password --username U [--keep-password] --password-stdin
  loom-server admin reset-mfa --username U
  loom-server version
  loom-server healthcheck
  loom-server unfurl-check URL...
  loom-server export --project ID|SLUG --out FILE.zip [--include-permissions] [--stale-ok]
  loom-server import --owner USERNAME [--add-members] FILE.zip
`

func run(args []string, stdin io.Reader, stdout, stderr io.Writer, getenv func(string) string) int {
	cmd := "serve"
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	var err error
	switch cmd {
	case "serve":
		err = serve(getenv, stderr)
	case "admin":
		err = admin(args, stdin, stdout, stderr, getenv)
	case "version", "--version", "-v":
		_, _ = fmt.Fprintln(stdout, "loom-server "+version.String())
		return 0
	case "healthcheck":
		err = healthcheck(getenv)
	case "export", "import":
		err = exportImport(cmd, args, stdout, stderr, getenv)
	case "unfurl-check":
		err = unfurlCheck(args, stdout, getenv)
	case "help", "-h", "--help":
		_, _ = io.WriteString(stdout, usage)
		return 0
	default:
		_, _ = fmt.Fprintf(stderr, "loom-server: unknown command %q\n%s", cmd, usage)
		return 2
	}
	if err != nil {
		var ue usageError
		if errors.As(err, &ue) {
			_, _ = fmt.Fprintf(stderr, "loom-server: %v\n%s", err, usage)
			return 2
		}
		_, _ = fmt.Fprintf(stderr, "loom-server: %v\n", err)
		return 1
	}
	return 0
}

type usageError struct{ msg string }

func (e usageError) Error() string { return e.msg }

func newLogger(w io.Writer) *slog.Logger {
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: slog.LevelInfo}))
}

func serve(getenv func(string) string, stderr io.Writer) error {
	log := newLogger(stderr)
	cfg, err := config.Load(getenv)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	a, err := app.New(ctx, cfg, log, app.Options{})
	if err != nil {
		return err
	}
	defer func() { _ = a.Close() }()

	public := &http.Server{
		Addr:              cfg.Listen,
		Handler:           a.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
		// No WriteTimeout: proxied sockets (LOOM_DEV_WS_PROXY) live long.
	}
	internal := &http.Server{
		Addr:              cfg.InternalListen,
		Handler:           a.InternalHandler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	errc := make(chan error, 2)
	for _, srv := range []*http.Server{public, internal} {
		ln, err := net.Listen("tcp", srv.Addr)
		if err != nil {
			return err
		}
		go func() {
			if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errc <- err
			}
		}()
	}
	log.Info("loom listening", "version", version.Version, "commit", version.Short(), "public", cfg.Listen, "internal", cfg.InternalListen, "url", cfg.Origin())
	if err := a.AnnounceSetup(ctx); err != nil {
		log.Error("setup check", "err", err)
	}
	bg, cancelBG := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { a.Run(bg); close(done) }()

	var serveErr error
	select {
	case <-ctx.Done():
		log.Info("shutting down")
	case serveErr = <-errc:
		log.Error("listener failed", "err", serveErr)
	}
	shut, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = public.Shutdown(shut)
	_ = internal.Shutdown(shut)
	cancelBG()
	<-done
	return serveErr
}

// healthcheck GETs /healthz on the local public listener. It reads only
// LOOM_LISTEN, so it works without the secrets in its environment.
func healthcheck(getenv func(string) string) error {
	listen := strings.TrimSpace(getenv("LOOM_LISTEN"))
	if listen == "" {
		listen = ":8080"
	}
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return fmt.Errorf("LOOM_LISTEN %q: %w", listen, err)
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	c := &http.Client{Timeout: 5 * time.Second}
	res, err := c.Get("http://" + net.JoinHostPort(host, port) + "/healthz")
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("healthz answered %d", res.StatusCode)
	}
	return nil
}
