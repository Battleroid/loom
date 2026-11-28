package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func base() map[string]string {
	return map[string]string{
		"LOOM_PUBLIC_URL":  "https://loom.example.com",
		"LOOM_SECRET_KEY":  strings.Repeat("k", 32),
		"LOOM_SYNC_SECRET": strings.Repeat("s", 32),
	}
}

func merge(a, b map[string]string) map[string]string {
	for k, v := range b {
		a[k] = v
	}
	return a
}

func TestLoadDefaults(t *testing.T) {
	c, err := Load(env(base()))
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != ":8080" || c.InternalListen != ":8081" || c.DataDir != "/data" || c.SyncInternalURL != "http://sync:1235" {
		t.Errorf("defaults: %+v", c)
	}
	if c.FilesDir != filepath.Join("/data", "files") {
		t.Errorf("files dir %q", c.FilesDir)
	}
	if !c.Secure() || c.Origin() != "https://loom.example.com" || c.WSOrigin() != "wss://loom.example.com" {
		t.Errorf("origin: %v %q %q", c.Secure(), c.Origin(), c.WSOrigin())
	}
	if c.OIDC.Enabled() || !c.PasswordLogin || c.OIDC.Name != "Gitea" || !c.OIDC.AutoProvision || c.OIDC.LinkByEmail {
		t.Errorf("auth defaults: %+v %v", c.OIDC, c.PasswordLogin)
	}
	if c.MaxUpload != 200<<20 || c.MaxBoardBytes != 2<<30 || c.MaxImport != 2<<30 || c.DevWSProxy != nil {
		t.Errorf("limits %d %d %v", c.MaxUpload, c.MaxBoardBytes, c.DevWSProxy)
	}
	h, _ := Load(env(merge(base(), map[string]string{"LOOM_PUBLIC_URL": "http://127.0.0.1:8080"})))
	if h.Secure() || h.WSOrigin() != "ws://127.0.0.1:8080" {
		t.Errorf("http origin %q", h.WSOrigin())
	}
}

func TestLoadErrors(t *testing.T) {
	k := strings.Repeat("k", 32)
	cases := map[string]map[string]string{
		"missing url":      {"LOOM_SECRET_KEY": k, "LOOM_SYNC_SECRET": k},
		"short key":        merge(base(), map[string]string{"LOOM_SECRET_KEY": "short"}),
		"short sync":       merge(base(), map[string]string{"LOOM_SYNC_SECRET": strings.Repeat("s", 31)}),
		"no sync":          merge(base(), map[string]string{"LOOM_SYNC_SECRET": ""}),
		"url path":         merge(base(), map[string]string{"LOOM_PUBLIC_URL": "https://a.example/loom"}),
		"bad scheme":       merge(base(), map[string]string{"LOOM_PUBLIC_URL": "ftp://a.example"}),
		"oidc no id":       merge(base(), map[string]string{"LOOM_OIDC_ISSUER": "https://git.example"}),
		"oidc http":        merge(base(), map[string]string{"LOOM_OIDC_ISSUER": "http://git.example", "LOOM_OIDC_CLIENT_ID": "x", "LOOM_OIDC_CLIENT_SECRET": "y"}),
		"sso only no sso":  merge(base(), map[string]string{"LOOM_PASSWORD_LOGIN": "false"}),
		"bad bool":         merge(base(), map[string]string{"LOOM_PASSWORD_LOGIN": "maybe"}),
		"bad cidr":         merge(base(), map[string]string{"LOOM_TRUSTED_PROXIES": "nope"}),
		"both secret":      merge(base(), map[string]string{"LOOM_SECRET_KEY_FILE": "/x"}),
		"bad size":         merge(base(), map[string]string{"LOOM_MAX_UPLOAD": "lots"}),
		"bad import size":  merge(base(), map[string]string{"LOOM_MAX_IMPORT": "0"}),
		"bad ws proxy":     merge(base(), map[string]string{"LOOM_DEV_WS_PROXY": "ws://x"}),
		"bad sync url":     merge(base(), map[string]string{"LOOM_SYNC_INTERNAL_URL": "sync:1235"}),
		"missing secret f": merge(base(), map[string]string{"LOOM_SYNC_SECRET": "", "LOOM_SYNC_SECRET_FILE": "/does/not/exist"}),
	}
	for name, m := range cases {
		if _, err := Load(env(m)); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestSecretFilesAndLists(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "key")
	if err := os.WriteFile(f, []byte(strings.Repeat("s", 40)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := base()
	delete(m, "LOOM_SYNC_SECRET")
	m["LOOM_SYNC_SECRET_FILE"] = f
	m["LOOM_TRUSTED_PROXIES"] = "172.20.0.0/14, 10.0.0.1"
	m["LOOM_OIDC_ISSUER"] = "https://git.example/"
	m["LOOM_OIDC_CLIENT_ID"] = "loom"
	m["LOOM_OIDC_CLIENT_SECRET_FILE"] = f
	m["LOOM_OIDC_ADMIN_GROUPS"] = "ops, ops:admins ,"
	m["LOOM_PASSWORD_LOGIN"] = "false"
	m["LOOM_MAX_UPLOAD"] = "1.5GB"
	m["LOOM_DEV_WS_PROXY"] = "http://127.0.0.1:1234"
	c, err := Load(env(m))
	if err != nil {
		t.Fatal(err)
	}
	if string(c.SyncSecret) != strings.Repeat("s", 40) || c.OIDC.ClientSecret != strings.Repeat("s", 40) {
		t.Errorf("secret file not trimmed: %q", c.SyncSecret)
	}
	if len(c.TrustedProxies) != 2 || c.TrustedProxies[1].Bits() != 32 {
		t.Errorf("prefixes: %v", c.TrustedProxies)
	}
	if c.OIDC.Issuer != "https://git.example" || len(c.OIDC.AdminGroups) != 2 || c.OIDC.AdminGroups[1] != "ops:admins" {
		t.Errorf("oidc: %+v", c.OIDC)
	}
	if c.PasswordLogin || c.MaxUpload != 1_500_000_000 || c.DevWSProxy.Host != "127.0.0.1:1234" {
		t.Errorf("misc: %v %d %v", c.PasswordLogin, c.MaxUpload, c.DevWSProxy)
	}
}

func TestParseSize(t *testing.T) {
	for in, want := range map[string]int64{"200MiB": 200 << 20, "2GiB": 2 << 30, "10": 10, "1 kb": 1000, "3TiB": 3 << 40} {
		if got, err := ParseSize(in); err != nil || got != want {
			t.Errorf("%q: %d %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "MiB", "2XB", "-"} {
		if _, err := ParseSize(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// Every variable Load reads is documented in docs/configuration.md.
func TestConfigurationDocCoversEveryVariable(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join("..", "..", "docs", "configuration.md"))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	_, _ = Load(func(k string) string {
		seen[k] = true
		return base()[k]
	})
	if len(seen) < 15 {
		t.Fatalf("only saw %d variables", len(seen))
	}
	for k := range seen {
		name := strings.TrimSuffix(k, "_FILE")
		if !strings.Contains(string(doc), "`"+name+"`") {
			t.Errorf("docs/configuration.md does not document %s", name)
		}
		if strings.HasSuffix(k, "_FILE") && !strings.Contains(string(doc), name+"_FILE") && !strings.Contains(string(doc), "`_FILE`") {
			t.Errorf("docs/configuration.md does not mention %s", k)
		}
	}
}

func TestDeletedBoardRetention(t *testing.T) {
	for _, c := range []struct {
		in   string
		want time.Duration
		bad  bool
	}{
		{"", 30 * 24 * time.Hour, false},
		{"7d", 7 * 24 * time.Hour, false},
		{"36h", 36 * time.Hour, false},
		{"0", 0, false},
		{"-1d", 0, true},
		{"-5h", 0, true},
		{"soon", 0, true},
	} {
		cfg, err := Load(env(merge(base(), map[string]string{"LOOM_DELETED_BOARD_RETENTION": c.in})))
		if (err != nil) != c.bad || (!c.bad && cfg.DeletedBoardRetention != c.want) {
			t.Errorf("%q: %v", c.in, err)
		}
	}
}

func TestSMTP(t *testing.T) {
	load := func(env map[string]string) (*Config, error) {
		e := merge(base(), env)
		return Load(func(k string) string { return e[k] })
	}
	if c, err := load(map[string]string{"LOOM_SMTP_PORT": "banana"}); err != nil || c.SMTP.Enabled() {
		t.Fatalf("a stray port with no host must not matter: %v", err)
	}
	c, err := load(map[string]string{"LOOM_SMTP_HOST": "smtp.example.com", "LOOM_SMTP_FROM": "loom <loom@example.com>"})
	if err != nil || !c.SMTP.Enabled() || c.SMTP.TLS != "starttls" || c.SMTP.Port != 587 || c.SMTP.Username != "" {
		t.Fatalf("defaults: %+v %v", c.SMTP, err)
	}
	for tls, port := range map[string]int{"tls": 465, "none": 25, "STARTTLS": 587} {
		c, err := load(map[string]string{"LOOM_SMTP_HOST": "h", "LOOM_SMTP_FROM": "a@example.com", "LOOM_SMTP_TLS": tls})
		if err != nil || c.SMTP.Port != port {
			t.Errorf("%s: port %d %v", tls, c.SMTP.Port, err)
		}
	}
	if c, _ := load(map[string]string{"LOOM_SMTP_HOST": "h", "LOOM_SMTP_FROM": "a@example.com", "LOOM_SMTP_PORT": "2525", "LOOM_SMTP_USERNAME": "u", "LOOM_SMTP_PASSWORD": "p"}); c.SMTP.Port != 2525 || c.SMTP.Password != "p" {
		t.Errorf("explicit values: %+v", c.SMTP)
	}
	for name, env := range map[string]map[string]string{
		"no from":       {"LOOM_SMTP_HOST": "h"},
		"bad from":      {"LOOM_SMTP_HOST": "h", "LOOM_SMTP_FROM": "not an address"},
		"bad tls":       {"LOOM_SMTP_HOST": "h", "LOOM_SMTP_FROM": "a@example.com", "LOOM_SMTP_TLS": "implicit"},
		"bad port":      {"LOOM_SMTP_HOST": "h", "LOOM_SMTP_FROM": "a@example.com", "LOOM_SMTP_PORT": "0"},
		"pass no user":  {"LOOM_SMTP_HOST": "h", "LOOM_SMTP_FROM": "a@example.com", "LOOM_SMTP_PASSWORD": "p"},
		"port not a no": {"LOOM_SMTP_HOST": "h", "LOOM_SMTP_FROM": "a@example.com", "LOOM_SMTP_PORT": "x"},
	} {
		if _, err := load(env); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	// Every LOOM_SMTP_* variable is in the docs, including those read only with a host.
	doc, _ := os.ReadFile(filepath.Join("..", "..", "docs", "configuration.md"))
	for _, n := range []string{"HOST", "PORT", "TLS", "USERNAME", "PASSWORD", "FROM"} {
		if !strings.Contains(string(doc), "`LOOM_SMTP_"+n+"`") {
			t.Errorf("docs/configuration.md lacks LOOM_SMTP_%s", n)
		}
	}
}
