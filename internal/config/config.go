// Package config loads process configuration from the environment.
//
// Every variable is LOOM_<NAME> (docs/configuration.md lists them all).
// Secrets can instead be read from a file named by LOOM_<NAME>_FILE.
package config

import (
	"errors"
	"fmt"
	netmail "net/mail"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Config is the process configuration. It is read once at startup.
type Config struct {
	PublicURL *url.URL // required, e.g. https://loom.example.com

	Listen         string // public listener, default :8080
	InternalListen string // sidecar-only listener, default :8081

	DataDir  string // default /data: loom.db and files/
	FilesDir string // <DataDir>/files

	SecretKey  []byte // >= 32 bytes; sessions and cookie sealing
	SyncSecret []byte // >= 32 bytes; shared with the sync sidecar

	SyncInternalURL string // the sidecar's internal API, default http://sync:1235

	TrustedProxies []netip.Prefix

	OIDC          OIDC
	SMTP          SMTP // outgoing mail; Host empty means mail is off
	PasswordLogin bool // default true; false allows SSO only
	// RequireMFA is who must set up a second factor for password sign-in:
	// "off" (default), "admins" or "all" (LOOM_REQUIRE_MFA).
	RequireMFA string

	MaxUpload     int64  // M4, default 200 MiB
	MaxBoardBytes int64  // M4, default 2 GiB
	MaxImport     int64  // M6, default 2 GiB: the largest project import
	MetaToken     string // M5: Instagram Graph oEmbed token
	// MaxUnfurlVideo is the largest og:video loom re-hosts (M5, default 25 MiB).
	MaxUnfurlVideo int64
	// UnfurlFixtures (tests and the e2e stack only) serves link previews
	// from this directory instead of the network.
	UnfurlFixtures string

	// MaxLibraryBytes is each user's library quota: their saved items'
	// media and re-hosted link assets (default 2 GiB).
	MaxLibraryBytes int64

	// DeletedBoardRetention is how long a soft-deleted board is kept before
	// it is purged with its docs, media and link previews (default 30 days;
	// 0 keeps deleted boards forever).
	DeletedBoardRetention time.Duration

	DevWSProxy *url.URL // dev only: reverse-proxy /ws/* here
}

// OIDC configures single sign-on. Disabled when Issuer is empty.
type OIDC struct {
	Issuer        string
	ClientID      string
	ClientSecret  string
	Name          string // button label, e.g. "Gitea"
	AutoProvision bool
	AllowedGroups []string
	AdminGroups   []string
	LinkByEmail   bool
}

// Enabled reports whether SSO is configured.
func (o OIDC) Enabled() bool { return o.Issuer != "" }

// SMTP configures outgoing mail. Disabled when Host is empty.
type SMTP struct {
	Host     string
	Port     int    // default follows TLS: 465 for tls, 587 for starttls, 25 for none
	TLS      string // "starttls" (default), "tls" or "none"
	Username string // empty: no authentication
	Password string
	From     string // "loom <loom@example.com>" or a bare address
}

// Enabled reports whether mail is configured.
func (s SMTP) Enabled() bool { return s.Host != "" }

// Load reads the configuration using getenv (os.Getenv in production).
func Load(getenv func(string) string) (*Config, error) {
	l := loader{getenv: getenv}
	c := &Config{
		Listen:          l.str("LISTEN", ":8080"),
		InternalListen:  l.str("INTERNAL_LISTEN", ":8081"),
		DataDir:         l.str("DATA_DIR", "/data"),
		SyncInternalURL: strings.TrimRight(l.str("SYNC_INTERNAL_URL", "http://sync:1235"), "/"),
	}
	c.PublicURL = l.url("PUBLIC_URL", true)
	c.FilesDir = filepath.Join(c.DataDir, "files")
	if u, err := url.Parse(c.SyncInternalURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		l.fail("LOOM_SYNC_INTERNAL_URL must be an absolute http(s) URL")
	}

	c.SecretKey = []byte(l.secret("SECRET_KEY"))
	if len(c.SecretKey) < 32 {
		l.fail("LOOM_SECRET_KEY must be at least 32 bytes (e.g. openssl rand -base64 48)")
	}
	c.SyncSecret = []byte(l.secret("SYNC_SECRET"))
	if len(c.SyncSecret) < 32 {
		l.fail("LOOM_SYNC_SECRET must be at least 32 bytes, and the same on the sync service")
	}

	c.TrustedProxies = l.prefixes("TRUSTED_PROXIES")

	c.OIDC = OIDC{
		Issuer:        strings.TrimRight(l.str("OIDC_ISSUER", ""), "/"),
		ClientID:      l.str("OIDC_CLIENT_ID", ""),
		ClientSecret:  l.secret("OIDC_CLIENT_SECRET"),
		Name:          l.str("OIDC_NAME", "Gitea"),
		AutoProvision: l.boolean("OIDC_AUTO_PROVISION", true),
		AllowedGroups: l.list("OIDC_ALLOWED_GROUPS"),
		AdminGroups:   l.list("OIDC_ADMIN_GROUPS"),
		LinkByEmail:   l.boolean("OIDC_LINK_BY_EMAIL", false),
	}
	if c.OIDC.Enabled() {
		if u, err := url.Parse(c.OIDC.Issuer); err != nil || u.Scheme != "https" || u.Host == "" {
			l.fail("LOOM_OIDC_ISSUER must be an https URL")
		}
		if c.OIDC.ClientID == "" || c.OIDC.ClientSecret == "" {
			l.fail("LOOM_OIDC_CLIENT_ID and LOOM_OIDC_CLIENT_SECRET are required with LOOM_OIDC_ISSUER")
		}
	}
	c.SMTP = l.smtp()
	c.PasswordLogin = l.boolean("PASSWORD_LOGIN", true)
	if !c.PasswordLogin && !c.OIDC.Enabled() {
		l.fail("LOOM_PASSWORD_LOGIN=false needs SSO (LOOM_OIDC_ISSUER), or nobody can sign in")
	}

	switch c.RequireMFA = strings.ToLower(l.str("REQUIRE_MFA", "off")); c.RequireMFA {
	case "off", "admins", "all":
	default:
		l.fail("LOOM_REQUIRE_MFA must be off, admins or all")
	}

	c.MaxUpload = l.size("MAX_UPLOAD", 200<<20)
	c.MaxBoardBytes = l.size("MAX_BOARD_BYTES", 2<<30)
	c.MaxImport = l.size("MAX_IMPORT", 2<<30)
	c.MaxLibraryBytes = l.size("MAX_LIBRARY_BYTES", 2<<30)
	c.MetaToken = l.secret("META_TOKEN")
	c.MaxUnfurlVideo = l.size("MAX_UNFURL_VIDEO", 25<<20)
	c.UnfurlFixtures = l.raw("UNFURL_FIXTURES")
	c.DeletedBoardRetention = l.duration("DELETED_BOARD_RETENTION", 30*24*time.Hour)

	if v := l.raw("DEV_WS_PROXY"); v != "" {
		u, err := url.Parse(v)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			l.fail("LOOM_DEV_WS_PROXY must be an http(s) URL such as http://127.0.0.1:1234")
		} else {
			c.DevWSProxy = u
		}
	}

	if err := l.err(); err != nil {
		return nil, err
	}
	return c, nil
}

// Secure reports whether the public origin is https (cookies get Secure and __Host-, HSTS is sent).
func (c *Config) Secure() bool { return c.PublicURL.Scheme == "https" }

// Origin returns scheme://host[:port] of the public URL.
func (c *Config) Origin() string { return c.PublicURL.Scheme + "://" + c.PublicURL.Host }

// WSOrigin returns the WebSocket origin of the public URL: wss://host or ws://host.
func (c *Config) WSOrigin() string {
	if c.Secure() {
		return "wss://" + c.PublicURL.Host
	}
	return "ws://" + c.PublicURL.Host
}

type loader struct {
	getenv func(string) string
	errs   []error
}

func (l *loader) fail(format string, a ...any) { l.errs = append(l.errs, fmt.Errorf(format, a...)) }

func (l *loader) err() error { return errors.Join(l.errs...) }

func (l *loader) raw(name string) string { return strings.TrimSpace(l.getenv("LOOM_" + name)) }

func (l *loader) str(name, def string) string {
	if v := l.raw(name); v != "" {
		return v
	}
	return def
}

// secret reads LOOM_<name>, or the contents of the file named by LOOM_<name>_FILE.
func (l *loader) secret(name string) string {
	v := l.getenv("LOOM_" + name)
	f := l.raw(name + "_FILE")
	switch {
	case v != "" && f != "":
		l.fail("set only one of LOOM_%s and LOOM_%s_FILE", name, name)
		return ""
	case f != "":
		b, err := os.ReadFile(f) // #nosec G304 -- operator-supplied path
		if err != nil {
			l.fail("LOOM_%s_FILE: %w", name, err)
			return ""
		}
		return strings.TrimSpace(string(b)) // as the sync sidecar does, so both derive the same keys
	default:
		return v
	}
}

// smtp reads LOOM_SMTP_*. With no host nothing else is read, so a stray
// LOOM_SMTP_PORT never stops a server that sends no mail.
func (l *loader) smtp() SMTP {
	s := SMTP{Host: l.str("SMTP_HOST", "")}
	if s.Host == "" {
		return s
	}
	s.TLS = strings.ToLower(l.str("SMTP_TLS", "starttls"))
	def := 0
	switch s.TLS {
	case "tls":
		def = 465
	case "starttls":
		def = 587
	case "none":
		def = 25
	default:
		l.fail("LOOM_SMTP_TLS must be starttls, tls or none")
	}
	s.Port = l.integer("SMTP_PORT", def)
	if s.Port < 1 || s.Port > 65535 {
		l.fail("LOOM_SMTP_PORT must be between 1 and 65535")
	}
	s.Username = l.str("SMTP_USERNAME", "")
	s.Password = l.secret("SMTP_PASSWORD")
	if s.Username == "" && s.Password != "" {
		l.fail("LOOM_SMTP_PASSWORD needs LOOM_SMTP_USERNAME")
	}
	s.From = l.str("SMTP_FROM", "")
	if s.From == "" {
		l.fail("LOOM_SMTP_FROM is required with LOOM_SMTP_HOST, e.g. loom <loom@example.com>")
	} else if a, err := netmail.ParseAddress(s.From); err != nil || a.Address == "" {
		l.fail("LOOM_SMTP_FROM must be an address such as loom@example.com or loom <loom@example.com>")
	}
	return s
}

func (l *loader) integer(name string, def int) int {
	v := l.raw(name)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		l.fail("LOOM_%s must be a whole number", name)
		return def
	}
	return n
}

func (l *loader) url(name string, required bool) *url.URL {
	v := l.raw(name)
	if v == "" {
		if required {
			l.fail("LOOM_%s is required", name)
		}
		return nil
	}
	u, err := url.Parse(strings.TrimRight(v, "/"))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		l.fail("LOOM_%s must be an absolute http(s) URL without query or fragment", name)
		return nil
	}
	if u.Path != "" {
		l.fail("LOOM_%s must not have a path; serve loom from the root of its host", name)
		return nil
	}
	return u
}

func (l *loader) boolean(name string, def bool) bool {
	v := l.raw(name)
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		l.fail("LOOM_%s must be true or false", name)
	}
	return b
}

// size reads a byte size: a number with an optional unit (B, KB, MB, GB,
// KiB, MiB, GiB, TiB).
func (l *loader) size(name string, def int64) int64 {
	v := l.raw(name)
	if v == "" {
		return def
	}
	n, err := ParseSize(v)
	if err != nil || n <= 0 {
		l.fail("LOOM_%s must be a size such as 200MiB", name)
		return def
	}
	return n
}

// ParseSize parses "200MiB", "2GiB", "1.5GB", "1048576".
func ParseSize(s string) (int64, error) {
	s = strings.TrimSpace(s)
	i := 0
	for i < len(s) && (s[i] >= '0' && s[i] <= '9' || s[i] == '.') {
		i++
	}
	num, unit := s[:i], strings.ToLower(strings.TrimSpace(s[i:]))
	f, err := strconv.ParseFloat(num, 64)
	if err != nil {
		return 0, fmt.Errorf("size %q", s)
	}
	mult := map[string]float64{
		"": 1, "b": 1,
		"kb": 1e3, "mb": 1e6, "gb": 1e9, "tb": 1e12,
		"kib": 1 << 10, "mib": 1 << 20, "gib": 1 << 30, "tib": 1 << 40,
	}[unit]
	if mult == 0 {
		return 0, fmt.Errorf("size %q: unknown unit", s)
	}
	return int64(f * mult), nil
}

func (l *loader) list(name string) []string {
	var out []string
	for _, f := range strings.Split(l.raw(name), ",") {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

func (l *loader) prefixes(name string) []netip.Prefix {
	var out []netip.Prefix
	for _, f := range l.list(name) {
		if !strings.Contains(f, "/") {
			a, err := netip.ParseAddr(f)
			if err != nil {
				l.fail("LOOM_%s: %q is not an address or CIDR", name, f)
				continue
			}
			out = append(out, netip.PrefixFrom(a, a.BitLen()))
			continue
		}
		p, err := netip.ParsePrefix(f)
		if err != nil {
			l.fail("LOOM_%s: %q is not an address or CIDR", name, f)
			continue
		}
		out = append(out, p.Masked())
	}
	return out
}

func (l *loader) duration(name string, def time.Duration) time.Duration {
	v := l.raw(name)
	if v == "" {
		return def
	}
	d, err := ParseDuration(v)
	if err != nil || d < 0 {
		l.fail("LOOM_%s must be a duration such as 30d or 720h (0 for never)", name)
		return def
	}
	return d
}

// ParseDuration parses a whole number of days ("30d") or a Go duration
// ("720h", "90m"). "0" is zero.
func ParseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "0" {
		return 0, nil
	}
	if days, ok := strings.CutSuffix(s, "d"); ok {
		n, err := strconv.Atoi(days)
		if err != nil || n < 0 || n > 100*365 {
			return 0, fmt.Errorf("duration %q", s)
		}
		return time.Duration(n) * 24 * time.Hour, nil
	}
	return time.ParseDuration(s)
}
