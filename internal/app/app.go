// Package app wires loom together: it opens the database, builds the
// feature services and returns the public and internal handlers.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"os"
	"path/filepath"

	"github.com/Battleroid/loom/internal/access"
	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/admin"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/avatars"
	"github.com/Battleroid/loom/internal/boards"
	"github.com/Battleroid/loom/internal/clientip"
	"github.com/Battleroid/loom/internal/config"
	"github.com/Battleroid/loom/internal/db"
	"github.com/Battleroid/loom/internal/exportimport"
	"github.com/Battleroid/loom/internal/invites"
	"github.com/Battleroid/loom/internal/keys"
	"github.com/Battleroid/loom/internal/library"
	"github.com/Battleroid/loom/internal/mail"
	"github.com/Battleroid/loom/internal/media"
	"github.com/Battleroid/loom/internal/prefs"
	"github.com/Battleroid/loom/internal/purge"
	"github.com/Battleroid/loom/internal/share"
	"github.com/Battleroid/loom/internal/syncapi"
	"github.com/Battleroid/loom/internal/syncclient"
	"github.com/Battleroid/loom/internal/synckey"
	"github.com/Battleroid/loom/internal/unfurl"
	"github.com/Battleroid/loom/internal/userscript"
	"github.com/Battleroid/loom/internal/version"
	"github.com/Battleroid/loom/internal/web"
)

// Options are dependencies tests replace.
type Options struct {
	OIDCClient *http.Client // nil: a client with timeouts
	Mail       mail.Sender  // nil: built from LOOM_SMTP_* (tests pass a *mail.Fake)
}

// App is a wired loom instance.
type App struct {
	Cfg      *config.Config
	Log      *slog.Logger
	DB       *db.DB
	Accounts *accounts.Service
	Boards   *boards.Service
	Share    *share.Service
	Admin    *admin.Service
	Invites  *invites.Service
	Keys     *keys.Service
	Access   *access.Resolver
	SyncAPI  *syncapi.API
	Sync     *syncclient.Client
	Media    *media.Service
	Unfurl   *unfurl.Service
	Purge    *purge.Purger
	// Mail sends outgoing email: a queued SMTP sender, or mail.Disabled{}
	// when LOOM_SMTP_HOST is unset. Check Mail.Enabled() before offering an
	// email option.
	Mail mail.Sender

	handler  http.Handler
	internal http.Handler
	routes   []web.Route
}

// New opens the database under cfg.DataDir, applies migrations and builds
// every service.
func New(ctx context.Context, cfg *config.Config, log *slog.Logger, opts Options) (*App, error) {
	if err := os.MkdirAll(cfg.FilesDir, 0o750); err != nil {
		return nil, fmt.Errorf("data dir: %w", err)
	}
	d, err := db.Open(ctx, filepath.Join(cfg.DataDir, "loom.db"))
	if err != nil {
		return nil, err
	}
	applied, err := d.Migrate(ctx)
	if err != nil {
		_ = d.Close()
		return nil, err
	}
	if len(applied) > 0 {
		log.Info("migrations applied", "migrations", applied)
	}
	a := &App{Cfg: cfg, Log: log, DB: d, Access: access.New(d)}
	if err := a.build(opts); err != nil {
		_ = d.Close()
		return nil, err
	}
	return a, nil
}

func (a *App) build(opts Options) error {
	cfg := a.Cfg
	assets, err := web.NewAssets()
	if err != nil {
		return err
	}
	site := func(r *http.Request) web.Site {
		s := web.Site{Name: "loom", Host: cfg.PublicURL.Host, OIDCEnabled: cfg.OIDC.Enabled(), OIDCName: cfg.OIDC.Name, PasswordLogin: cfg.PasswordLogin}
		if p := auth.FromContext(r.Context()); p != nil {
			s.UserAvatar, s.UserAvatarLarge = avatars.Own(r.Context(), a.DB.R, p.UserID)
		}
		return s
	}
	render, err := web.NewRenderer(assets, site, a.Log)
	if err != nil {
		return err
	}
	errs := &web.ErrorPages{R: render}
	a.Mail = opts.Mail
	if a.Mail == nil {
		a.Mail = buildMail(cfg, a.Log)
	}
	if a.Accounts, err = accounts.New(accounts.Deps{Cfg: cfg, Log: a.Log, DB: a.DB, Render: render, Errors: errs, OIDCClient: opts.OIDCClient}); err != nil {
		return err
	}
	bearer := synckey.Bearer(cfg.SyncSecret)
	a.SyncAPI = syncapi.New(syncapi.Deps{DB: a.DB, Log: a.Log, Bearer: bearer})
	a.Sync = syncclient.New(cfg.SyncInternalURL, bearer, nil)
	if err := a.Access.UseViewCookie(cfg.SecretKey, cfg.Secure()); err != nil {
		return err
	}
	a.Share = share.New(share.Deps{DB: a.DB, Log: a.Log, Render: render, Errors: errs, Access: a.Access, Sync: a.Sync, Origin: cfg.Origin(), Mail: a.Mail})
	a.Accounts.SetKicker(a.Share.Kicker())
	a.Boards = boards.New(boards.Deps{DB: a.DB, Log: a.Log, Render: render, Errors: errs, Access: a.Access, TicketKey: synckey.Ticket(cfg.SyncSecret), Kick: a.Share.Kicker()})
	a.Invites = invites.New(invites.Deps{DB: a.DB, Log: a.Log, Render: render, Errors: errs, Accounts: a.Accounts, Mail: a.Mail, Origin: cfg.Origin(), SiteName: "loom", PasswordLogin: cfg.PasswordLogin, OIDCName: ssoName(cfg)})
	a.Admin = admin.New(admin.Deps{DB: a.DB, Log: a.Log, Render: render, Errors: errs, Accounts: a.Accounts, Kick: a.Share.Kicker(), PasswordLogin: cfg.PasswordLogin, OIDCName: cfg.OIDC.Name,
		Invites: a.Invites, Mail: a.Mail, OIDC: cfg.OIDC, Origin: cfg.Origin(), OIDCClient: opts.OIDCClient})

	rt := web.NewRouter(web.NewCSP(cfg.Origin(), cfg.WSOrigin()), errs)
	rt.Handle("GET /static/", assets.Handler(), web.Public(), web.PasswordChange())
	rt.HandleFunc("GET /healthz", a.healthz, web.Public(), web.PasswordChange())
	a.Accounts.Register(rt)
	a.Boards.Register(rt)
	avatars.New(avatars.Deps{DB: a.DB, Log: a.Log, Errors: errs}).Register(rt)
	a.Media = media.New(media.Deps{DB: a.DB, Log: a.Log, Errors: errs, Access: a.Access, FilesDir: cfg.FilesDir, MaxUpload: cfg.MaxUpload, MaxBoardBytes: cfg.MaxBoardBytes, Flusher: a.Sync})
	a.Media.Register(rt)
	a.Share.Register(rt)
	exportimport.New(exportimport.Deps{DB: a.DB, Log: a.Log, Errors: errs, Access: a.Access, Cfg: cfg, Sync: a.Sync, Media: a.Media, MaxImport: cfg.MaxImport}).Register(rt)
	a.Admin.Register(rt)
	a.Invites.Register(rt)
	a.Unfurl = unfurl.New(unfurl.Deps{DB: a.DB, Log: a.Log, Errors: errs, Access: a.Access, Cfg: cfg, Flusher: a.Sync})
	a.Unfurl.Register(rt)
	prefs.New(prefs.Deps{DB: a.DB, Log: a.Log, Errors: errs}).Register(rt)
	userscript.New(userscript.Deps{PublicURL: cfg.PublicURL, Version: version.Version}).Register(rt)
	a.Keys = keys.New(keys.Deps{DB: a.DB, Log: a.Log, Errors: errs})
	a.Keys.Register(rt)
	library.New(library.Deps{DB: a.DB, Log: a.Log, Errors: errs, Render: render, Access: a.Access, Media: a.Media, Unfurl: a.Unfurl, MaxBytes: cfg.MaxLibraryBytes}).Register(rt)
	a.Purge = purge.New(purge.Deps{DB: a.DB, Log: a.Log, Media: a.Media, Unfurls: a.Unfurl, Retention: cfg.DeletedBoardRetention})
	if cfg.DevWSProxy != nil {
		rt.Handle("GET /ws/{board}", devWSProxy(cfg, a.Log), web.Public(), web.Redact())
		a.Log.Warn("LOOM_DEV_WS_PROXY is set: proxying /ws/* to the sync sidecar (dev only)", "target", cfg.DevWSProxy.Host)
	}
	a.routes = rt.Routes()

	cop := http.NewCrossOriginProtection()
	a.handler = web.Chain(rt.Handler(),
		clientip.Resolver{Trusted: cfg.TrustedProxies}.Middleware, // first, so the request log has the address
		web.Logging(a.Log),
		web.Recover(a.Log, errs),
		web.SecurityHeaders(cfg.Secure()),
		web.Authenticate(a.Accounts, a.Keys, cop, errs, a.Log),
	)
	internal := a.SyncAPI.Handler()
	a.internal = web.Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		web.SetLogPattern(r, "internal "+r.Method)
		internal.ServeHTTP(w, r)
	}),
		clientip.Resolver{}.Middleware, // the sidecar is the direct peer: no proxies to trust
		web.Logging(a.Log.With("listener", "internal")),
		web.Recover(a.Log, &web.ErrorPages{}),
	)
	return nil
}

// buildMail is the SMTP sender behind a queue, or mail.Disabled without a host.
func buildMail(cfg *config.Config, log *slog.Logger) mail.Sender {
	if !cfg.SMTP.Enabled() {
		return mail.Disabled{}
	}
	log.Info("mail is on", "host", cfg.SMTP.Host, "port", cfg.SMTP.Port, "tls", cfg.SMTP.TLS)
	return mail.NewQueue(mail.NewSMTP(cfg.SMTP), log, 0)
}

// devWSProxy reverse-proxies /ws/* to the sidecar, WebSocket upgrades
// included (httputil.ReverseProxy hijacks through the response writers'
// Unwrap). The Origin header passes through unchanged for the sidecar's
// check against LOOM_PUBLIC_URL.
func devWSProxy(cfg *config.Config, log *slog.Logger) http.Handler {
	target := cfg.DevWSProxy
	return &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.SetXForwarded()
			pr.Out.Host = pr.In.Host
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			log.WarnContext(r.Context(), "dev ws proxy", "err", err)
			w.WriteHeader(http.StatusBadGateway)
		},
	}
}

func (a *App) healthz(w http.ResponseWriter, r *http.Request) {
	if err := a.DB.R.PingContext(r.Context()); err != nil {
		a.Log.ErrorContext(r.Context(), "healthz", "err", err)
		http.Error(w, "database unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("ok\n"))
}

// Handler is the public listener's handler (LOOM_LISTEN).
func (a *App) Handler() http.Handler { return a.handler }

// InternalHandler is the sidecar-only listener's handler (LOOM_INTERNAL_LISTEN).
func (a *App) InternalHandler() http.Handler { return a.internal }

// Routes lists the public routes (tests audit them).
func (a *App) Routes() []web.Route { return a.routes }

// Run does background work until ctx ends.
func (a *App) Run(ctx context.Context) {
	go a.Media.Run(ctx)
	go a.Unfurl.Run(ctx)
	go a.Share.Run(ctx)
	go a.Purge.Run(ctx)
	keysDone := make(chan struct{}) // its last flush must land before the database closes
	go func() { a.Keys.Run(ctx); close(keysDone) }()
	defer func() { <-keysDone }()
	if q, ok := a.Mail.(*mail.Queue); ok {
		// Run returns once the queue has made its last try at what is left, so
		// shutdown waits for it, as it does for the session flush.
		mailDone := make(chan struct{})
		go func() { q.Run(ctx); close(mailDone) }()
		defer func() { <-mailDone }()
	}
	a.Accounts.Run(ctx)
}

// AnnounceSetup logs the first-run setup link when no account exists yet.
func (a *App) AnnounceSetup(ctx context.Context) error {
	link, ok, err := a.Accounts.SetupURL(ctx)
	if err != nil || !ok {
		return err
	}
	// The one log line that carries a token, on purpose: it is how the
	// operator reaches /setup. It stops working once an account exists.
	a.Log.Warn("first-run setup: open " + link + " to create the first admin (or use: loom-server admin create-user)")
	return nil
}

// Close closes the database.
func (a *App) Close() error {
	if a.DB == nil {
		return errors.New("app: not open")
	}
	return a.DB.Close()
}

// ssoName is the SSO button label when SSO is configured, else "".
func ssoName(cfg *config.Config) string {
	if !cfg.OIDC.Enabled() {
		return ""
	}
	return cfg.OIDC.Name
}
