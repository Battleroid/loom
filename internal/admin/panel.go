package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/mail"
	"github.com/Battleroid/loom/internal/netguard"
	"github.com/Battleroid/loom/internal/version"
	"github.com/Battleroid/loom/internal/web"
)

// The admin panel's sections, in nav order (templates/_partials/admin.html).
const (
	SectionOverview = "overview"
	SectionUsers    = "users"
	SectionInvites  = "invites"
	SectionAudit    = "audit"
	SectionSSO      = "sso"
)

// panel renders one section of /admin. Every section shares the nav and
// admin.css; data is the section's own.
func (s *Service) panel(w http.ResponseWriter, r *http.Request, section, title string, data map[string]any, scripts ...string) {
	data["Section"] = section
	s.d.Render.Page(w, r, http.StatusOK, "admin/"+section, web.Page{
		Title: title + " · Admin", Scripts: append([]string{"js/admin.js"}, scripts...), Styles: []string{"css/perms.css", "css/admin.css"}, Data: data,
	})
}

func (s *Service) mailer() mail.Sender {
	if s.d.Mail == nil {
		return mail.Disabled{}
	}
	return s.d.Mail
}

// --- overview ---------------------------------------------------------------

// Overview is the /admin summary.
type Overview struct {
	Users, ActiveUsers, Admins, Disabled int
	Projects, Archived, Boards           int
	PendingInvites                       int
	MediaBytes, PreviewBytes, DBBytes    int64
	Version                              string
	MailEnabled, SSOEnabled              bool
	SSOName                              string
	Recent                               []AuditRow
}

// StorageBytes is everything loom keeps on disk that it counts.
func (o Overview) StorageBytes() int64 { return o.MediaBytes + o.PreviewBytes + o.DBBytes }

// Share is part's share of the storage total, as a CSS percentage.
func (o Overview) Share(part int64) string {
	t := o.StorageBytes()
	if t == 0 {
		return "0%"
	}
	return fmt.Sprintf("%.1f%%", float64(part)*100/float64(t))
}

func (s *Service) overview(ctx context.Context) (*Overview, error) {
	o := &Overview{Version: version.Version, MailEnabled: s.mailer().Enabled(), SSOEnabled: s.d.OIDC.Enabled(), SSOName: s.d.OIDC.Name}
	q := s.d.DB.R
	if err := q.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(status = 'active'), 0), coalesce(sum(role = 'admin' AND status = 'active'), 0), coalesce(sum(status = 'disabled'), 0) FROM users`).
		Scan(&o.Users, &o.ActiveUsers, &o.Admins, &o.Disabled); err != nil {
		return nil, err
	}
	if err := q.QueryRowContext(ctx, `SELECT coalesce(sum(archived_at IS NULL), 0), coalesce(sum(archived_at IS NOT NULL), 0) FROM projects`).Scan(&o.Projects, &o.Archived); err != nil {
		return nil, err
	}
	if err := q.QueryRowContext(ctx, `SELECT count(*) FROM boards b JOIN projects p ON p.id = b.project_id WHERE b.deleted_at IS NULL AND p.archived_at IS NULL`).Scan(&o.Boards); err != nil {
		return nil, err
	}
	if err := q.QueryRowContext(ctx, `SELECT count(*) FROM invites WHERE used_at IS NULL AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > ?)`, time.Now().UnixMilli()).Scan(&o.PendingInvites); err != nil {
		return nil, err
	}
	// Blobs are stored once per sha256, however many rows share them.
	if err := q.QueryRowContext(ctx, `SELECT coalesce(sum(size), 0) FROM (SELECT max(size) AS size FROM media GROUP BY sha256)`).Scan(&o.MediaBytes); err != nil {
		return nil, err
	}
	if err := q.QueryRowContext(ctx, `SELECT coalesce(sum(size), 0) FROM (SELECT max(size) AS size FROM unfurl_assets GROUP BY sha256)`).Scan(&o.PreviewBytes); err != nil {
		return nil, err
	}
	if err := q.QueryRowContext(ctx, `SELECT page_count * page_size FROM pragma_page_count(), pragma_page_size()`).Scan(&o.DBBytes); err != nil {
		return nil, err
	}
	recent, err := s.audit(ctx, AuditFilter{Limit: 8})
	if err != nil {
		return nil, err
	}
	o.Recent = recent.Rows
	return o, nil
}

// overviewPage handles GET /admin.
func (s *Service) overviewPage(w http.ResponseWriter, r *http.Request) {
	o, err := s.overview(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	me, err := s.d.Accounts.Store().User(r.Context(), auth.FromContext(r.Context()).UserID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.panel(w, r, SectionOverview, "Overview", map[string]any{"O": o, "MyEmail": me.Email})
}

// sendTestEmail handles POST /api/admin/mail/test: one email to the
// admin's own address, so they see that SMTP works.
func (s *Service) sendTestEmail(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !s.mailer().Enabled() {
		s.d.Errors.Error(w, r, http.StatusConflict, "Email is not set up on this server.")
		return
	}
	if ok, wait := s.mailTest.Allow("mail:" + auth.FromContext(ctx).UserID); !ok {
		w.Header().Set("Retry-After", fmt.Sprint(int(wait.Seconds())+1))
		s.d.Errors.Error(w, r, http.StatusTooManyRequests, "Too many test emails. Try again in a minute.")
		return
	}
	me, err := s.d.Accounts.Store().User(ctx, auth.FromContext(ctx).UserID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if me.Email == "" {
		s.d.Errors.Error(w, r, http.StatusConflict, "Your account has no email address to send the test to.")
		return
	}
	host := strings.TrimPrefix(strings.TrimPrefix(s.d.Origin, "https://"), "http://")
	msg := mail.Message{To: []string{me.Email}, Subject: "loom test email from " + host,
		Text: "This is a test email from loom at " + host + ".\n\nIf you can read it, invites by email will reach people too.\n"}
	sendErr := s.mailer().Send(ctx, msg)
	details := map[string]any{"to": me.Email, "ok": sendErr == nil}
	if err := accounts.Record(r, s.d.DB, "mail.test", "user:"+me.ID, details); err != nil {
		s.d.Log.WarnContext(ctx, "audit mail.test", "err", err)
	}
	if sendErr != nil {
		s.d.Log.WarnContext(ctx, "test email not sent", "err", sendErr)
		s.d.Errors.Error(w, r, http.StatusBadGateway, "The test email could not be sent: "+sendErr.Error())
		return
	}
	web.JSON(w, http.StatusOK, map[string]any{"to": me.Email})
}

// --- invites ----------------------------------------------------------------

// invitesPage handles GET /admin/invites.
func (s *Service) invitesPage(w http.ResponseWriter, r *http.Request) {
	if s.d.Invites == nil {
		s.d.Errors.NotFound(w, r)
		return
	}
	in, err := s.d.Invites.Store().List(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	pending := 0
	for _, i := range in {
		if i.Pending() {
			pending++
		}
	}
	s.panel(w, r, SectionInvites, "Invites", map[string]any{"Invites": in, "Pending": pending, "Mail": s.d.Invites.MailEnabled(), "SSOName": s.ssoName()})
}

func (s *Service) ssoName() string {
	if !s.d.OIDC.Enabled() {
		return ""
	}
	return s.d.OIDC.Name
}

// --- single sign-on ---------------------------------------------------------

// ssoPage handles GET /admin/sso: the OIDC settings as loom read them
// (never the client secret) and the callback URL to give the provider.
func (s *Service) ssoPage(w http.ResponseWriter, r *http.Request) {
	o := s.d.OIDC
	s.panel(w, r, SectionSSO, "Single sign-on", map[string]any{
		"Enabled": o.Enabled(), "OIDC": o, "HasSecret": o.ClientSecret != "",
		"Callback": s.d.Origin + "/auth/oidc/callback", "PasswordLogin": s.d.PasswordLogin,
	})
}

// Discovery is the result of fetching the issuer's discovery document.
type Discovery struct {
	OK        bool              `json:"ok"`
	URL       string            `json:"url"`
	Via       string            `json:"via"` // "netguard" (a public issuer) or "direct" (a private one, as configured)
	Issuer    string            `json:"issuer"`
	Endpoints map[string]string `json:"endpoints"`
	Error     string            `json:"error,omitempty"`
	Millis    int64             `json:"ms"`
}

// testDiscovery handles POST /api/admin/sso/test. It takes no URL: it only
// ever fetches the configured issuer's discovery document, fresh. A public
// issuer on a standard port goes through netguard (public addresses only,
// checked at dial time); any other issuer is the operator's own, usually
// Gitea on the LAN, and is reached the way sign-in reaches it.
func (s *Service) testDiscovery(w http.ResponseWriter, r *http.Request) {
	if !s.d.OIDC.Enabled() {
		s.d.Errors.Error(w, r, http.StatusConflict, "Single sign-on is not configured.")
		return
	}
	ctx := r.Context()
	if ok, wait := s.ssoTest.Allow("sso:" + auth.FromContext(ctx).UserID); !ok {
		w.Header().Set("Retry-After", fmt.Sprint(int(wait.Seconds())+1))
		s.d.Errors.Error(w, r, http.StatusTooManyRequests, "Too many tests. Try again in a minute.")
		return
	}
	d := s.discover(ctx)
	if err := accounts.Record(r, s.d.DB, "sso.discovery_test", "", map[string]any{"ok": d.OK, "via": d.Via, "error": d.Error}); err != nil {
		s.d.Log.WarnContext(ctx, "audit sso test", "err", err)
	}
	web.JSON(w, http.StatusOK, d)
}

const maxDiscovery = 1 << 20

func (s *Service) discover(ctx context.Context) Discovery {
	issuer := strings.TrimRight(s.d.OIDC.Issuer, "/")
	d := Discovery{URL: issuer + "/.well-known/openid-configuration", Endpoints: map[string]string{}}
	start := time.Now()
	defer func() { d.Millis = time.Since(start).Milliseconds() }()
	u, err := url.Parse(d.URL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		d.Error = "LOOM_OIDC_ISSUER is not an http(s) URL."
		return d
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var body []byte
	if s.publicIssuer(ctx, u) {
		d.Via = "netguard"
		g := s.d.Guard
		if g == nil {
			g = netguard.New(netguard.Options{Timeout: 10 * time.Second, UserAgent: "loom (+sso discovery test)"})
		}
		res, err := g.Get(ctx, netguard.Request{URL: d.URL, Accept: "application/json", Max: maxDiscovery})
		if err != nil {
			d.Error = err.Error()
			return d
		}
		body = res.Body
	} else {
		d.Via = "direct"
		c := s.d.OIDCClient
		if c == nil {
			c = &http.Client{}
		}
		cp := *c
		cp.Timeout = 10 * time.Second
		cp.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.URL, nil)
		if err != nil {
			d.Error = err.Error()
			return d
		}
		req.Header.Set("Accept", "application/json")
		res, err := cp.Do(req)
		if err != nil {
			d.Error = err.Error()
			return d
		}
		defer func() { _ = res.Body.Close() }()
		if res.StatusCode != http.StatusOK {
			d.Error = fmt.Sprintf("The issuer answered %d.", res.StatusCode)
			return d
		}
		if body, err = io.ReadAll(io.LimitReader(res.Body, maxDiscovery+1)); err != nil {
			d.Error = err.Error()
			return d
		}
		if len(body) > maxDiscovery {
			d.Error = "The discovery document is larger than 1 MiB."
			return d
		}
	}
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		d.Error = "The answer is not a JSON discovery document."
		return d
	}
	d.Issuer, _ = doc["issuer"].(string)
	for _, k := range []string{"authorization_endpoint", "token_endpoint", "userinfo_endpoint", "jwks_uri"} {
		if v, ok := doc[k].(string); ok {
			d.Endpoints[k] = v
		}
	}
	switch {
	case strings.TrimRight(d.Issuer, "/") != issuer:
		d.Error = fmt.Sprintf("The document names the issuer %q, not %q.", d.Issuer, issuer)
	case d.Endpoints["authorization_endpoint"] == "" || d.Endpoints["token_endpoint"] == "" || d.Endpoints["jwks_uri"] == "":
		d.Error = "The document lacks an authorization, token or JWKS endpoint."
	default:
		d.OK = true
	}
	return d
}

// publicIssuer reports whether u's host resolves only to public addresses
// on a port netguard allows. A lookup failure counts as public, so the
// guarded client reports it.
func (s *Service) publicIssuer(ctx context.Context, u *url.URL) bool {
	if netguard.CheckURL(u) != nil {
		return false
	}
	host := u.Hostname()
	var addrs []netip.Addr
	if a, err := netip.ParseAddr(host); err == nil {
		addrs = []netip.Addr{a}
	} else {
		res := s.d.Resolver
		if res == nil {
			res = net.DefaultResolver
		}
		got, err := res.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return true
		}
		addrs = got
	}
	for _, a := range addrs {
		if netguard.CheckAddr(a.Unmap()) != nil {
			return false
		}
	}
	return len(addrs) > 0
}

// --- audit log --------------------------------------------------------------

// auditPage handles GET /admin/audit?actor=&action=&from=&to=&before=&after=.
func (s *Service) auditPage(w http.ResponseWriter, r *http.Request) {
	f, msg := parseAuditFilter(r)
	page, err := s.audit(r.Context(), f)
	if errors.Is(err, errNoSuchActor) {
		page, err = &AuditPage{Rows: []AuditRow{}}, nil
		msg = "No account is called " + f.Actor + "."
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	actions, err := s.auditActions(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.panel(w, r, SectionAudit, "Audit log", map[string]any{"F": f, "Page": page, "Table": s.auditTable(r.Context(), page.Rows), "Actions": actions, "Categories": auditCategories, "FilterError": msg})
}

// listAudit handles GET /api/admin/audit with the page's filters:
// {"entries":[AuditRow],"older":id|0,"newer":id|0}.
func (s *Service) listAudit(w http.ResponseWriter, r *http.Request) {
	f, msg := parseAuditFilter(r)
	if msg != "" {
		s.d.Errors.Error(w, r, http.StatusUnprocessableEntity, msg)
		return
	}
	page, err := s.audit(r.Context(), f)
	if errors.Is(err, errNoSuchActor) {
		page, err = &AuditPage{Rows: []AuditRow{}}, nil
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	web.JSON(w, http.StatusOK, map[string]any{"entries": page.Rows, "older": page.Older, "newer": page.Newer})
}

// Human formats a byte count (1.4 GiB).
func (Overview) Human(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
