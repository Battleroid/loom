package userscript_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/testutil"
	"github.com/Battleroid/loom/internal/userscript"
)

// meta returns the metadata block's lines, and the rest of the script.
func meta(t *testing.T, script string) ([]string, string) {
	t.Helper()
	const start, end = "// ==UserScript==\n", "// ==/UserScript==\n"
	if !strings.HasPrefix(script, start) {
		t.Fatalf("script does not start with the metadata block:\n%.200s", script)
	}
	head, rest, ok := strings.Cut(script[len(start):], end)
	if !ok {
		t.Fatal("no end of the metadata block")
	}
	return strings.Split(strings.TrimSuffix(head, "\n"), "\n"), rest
}

// values maps each @key to its values, in order.
func values(t *testing.T, lines []string) map[string][]string {
	t.Helper()
	re := regexp.MustCompile(`^// @(\S+)(?:\s+(\S.*))?$`)
	out := map[string][]string{}
	for _, l := range lines {
		m := re.FindStringSubmatch(l)
		if m == nil {
			t.Fatalf("metadata line %q is not // @key value", l)
		}
		out[m[1]] = append(out[m[1]], m[2])
	}
	return out
}

// loomLiteral is the JS string the script uses as the instance.
func loomLiteral(t *testing.T, body string) string {
	t.Helper()
	re := regexp.MustCompile(`(?m)^  const LOOM = (.*);$`)
	all := re.FindAllStringSubmatch(body, -1)
	if len(all) != 1 {
		t.Fatalf("want one `const LOOM = …;` line, got %d", len(all))
	}
	var s string
	if err := json.Unmarshal([]byte(all[0][1]), &s); err != nil {
		t.Fatalf("LOOM is not a single string literal: %s (%v)", all[0][1], err)
	}
	return s
}

func TestServedScript(t *testing.T) {
	s := testutil.NewServer(t)
	for _, signedIn := range []bool{false, true} {
		c := s.Client()
		if signedIn {
			c = s.SignIn(t, s.CreateUser(t, "ann", auth.RoleUser).ID)
		}
		res, body := testutil.Do(t, c, s.Request(t, "GET", userscript.Path, nil))
		if res.StatusCode != 200 {
			t.Fatalf("signed in %v: %d", signedIn, res.StatusCode)
		}
		if ct := res.Header.Get("Content-Type"); ct != "text/javascript; charset=utf-8" {
			t.Errorf("Content-Type %q", ct)
		}
		if cd := res.Header.Get("Content-Disposition"); !strings.HasPrefix(cd, "inline") {
			t.Errorf("Content-Disposition %q", cd)
		}
		if res.Header.Get("X-Content-Type-Options") != "nosniff" || res.Header.Get("ETag") == "" {
			t.Errorf("headers %v", res.Header)
		}

		lines, rest := meta(t, body)
		v := values(t, lines)
		u, _ := url.Parse(s.URL)
		want := map[string][]string{
			"name":        {"loom: send to library"},
			"namespace":   {s.URL},
			"match":       {"https://x.com/*", "https://twitter.com/*", "https://www.instagram.com/*"},
			"grant":       {"GM_xmlhttpRequest", "GM_getValue", "GM_setValue", "GM_registerMenuCommand", "GM_notification", "GM_openInTab"},
			"connect":     {u.Hostname()},
			"downloadURL": {s.URL + userscript.Path},
			"updateURL":   {s.URL + userscript.Path},
		}
		for k, w := range want {
			if strings.Join(v[k], "|") != strings.Join(w, "|") {
				t.Errorf("@%s = %q, want %q", k, v[k], w)
			}
		}
		if len(v["version"]) != 1 || !regexp.MustCompile(`^0\.0\.0\.\d{14}$`).MatchString(v["version"][0]) {
			t.Errorf("dev @version = %q", v["version"])
		}
		if got := loomLiteral(t, rest); got != s.URL {
			t.Errorf("LOOM = %q, want %q", got, s.URL)
		}
	}

	// Conditional requests and HEAD work, so update checks are cheap.
	c := s.Client()
	res, _ := testutil.Do(t, c, s.Request(t, "GET", userscript.Path, nil))
	req := s.Request(t, "GET", userscript.Path, nil)
	req.Header.Set("If-None-Match", res.Header.Get("ETag"))
	if res, _ := testutil.Do(t, c, req); res.StatusCode != http.StatusNotModified {
		t.Errorf("If-None-Match: %d", res.StatusCode)
	}
	if res, body := testutil.Do(t, c, s.Request(t, "HEAD", userscript.Path, nil)); res.StatusCode != 200 || body != "" {
		t.Errorf("HEAD: %d %q", res.StatusCode, body)
	}
}

func TestScriptVersion(t *testing.T) {
	at := time.Date(2026, 11, 28, 9, 5, 7, 0, time.FixedZone("x", 3600))
	for in, want := range map[string]string{
		"0.2.0":                 "0.2.0",
		"1.10.3-rc.1":           "1.10.3-rc.1",
		"dev":                   "0.0.0.20261128080507",
		"":                      "0.0.0.20261128080507",
		"0.2.0\n// @grant none": "0.0.0.20261128080507",
	} {
		if got := userscript.ScriptVersion(in, at); got != want {
			t.Errorf("ScriptVersion(%q) = %q, want %q", in, got, want)
		}
	}
	// Later dev starts sort higher (managers compare dotted numbers).
	if a, b := userscript.ScriptVersion("dev", at), userscript.ScriptVersion("dev", at.Add(time.Second)); a >= b {
		t.Errorf("%s >= %s", a, b)
	}
}

// A hostile LOOM_PUBLIC_URL (config refuses all of these, but the template
// must not rely on that) stays a string: it never adds a metadata line, never
// ends the metadata comment, and never leaves its JS string literal.
func TestHostileOrigin(t *testing.T) {
	normal, _ := meta(t, string(userscript.Render(&url.URL{Scheme: "https", Host: "loom.example.com"}, "0.2.0")))
	parsed, err := url.Parse(`https://x.example/";alert(1);//`)
	if err != nil {
		t.Fatal(err)
	}
	for name, u := range map[string]*url.URL{
		"path":        parsed,
		"quote":       {Scheme: "https", Host: `x.example";alert(1);//`},
		"newline":     {Scheme: "https", Host: "x.example\n// @grant none\n// @require https://evil.example/a.js"},
		"separators":  {Scheme: "https", Host: "x.example\u2028alert(1)\u2029//\r"},
		"script tags": {Scheme: "https", Host: "x.example</script><script>alert(1)</script>"},
		"backslash":   {Scheme: "https", Host: `x.example\";alert(1);//`},
	} {
		t.Run(name, func(t *testing.T) {
			script := string(userscript.Render(u, "0.2.0"))
			lines, rest := meta(t, script)
			if len(lines) != len(normal) {
				t.Fatalf("metadata has %d lines, want %d:\n%s", len(lines), len(normal), strings.Join(lines, "\n"))
			}
			v := values(t, lines)
			if len(v["grant"]) != 6 || len(v["require"]) != 0 || len(v["connect"]) != 1 {
				t.Errorf("metadata changed: %v", v)
			}
			for _, l := range lines {
				if strings.ContainsAny(l, "\r\u2028\u2029") {
					t.Errorf("line terminator in %q", l)
				}
			}
			if strings.ContainsAny(script, "\u2028\u2029\r") {
				t.Error("raw U+2028, U+2029 or CR in the script")
			}
			if got, want := loomLiteral(t, rest), u.Scheme+"://"+u.Host; got != want {
				t.Errorf("LOOM = %q, want %q", got, want)
			}
			if strings.Contains(rest, "<script") {
				t.Errorf("hostile text left raw in the body")
			}
			nodeCheck(t, script)
		})
	}
}

// nodeCheck parses the script with node when it is installed, so a broken
// literal fails here rather than in a browser.
func nodeCheck(t *testing.T, script string) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		return
	}
	f := filepath.Join(t.TempDir(), "loom.user.js")
	if err := os.WriteFile(f, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, "--check", f).CombinedOutput(); err != nil { // #nosec G204 -- test-only, fixed args
		t.Errorf("node --check: %v\n%s", err, out)
	}
}

// The script only ever talks to the instance, sends only the permalink, and
// never sends cookies.
func TestScriptSendsOnlyThePermalink(t *testing.T) {
	script := string(userscript.Render(&url.URL{Scheme: "https", Host: "loom.example.com"}, "0.2.0"))
	if n := strings.Count(script, "GM_xmlhttpRequest("); n != 1 {
		t.Errorf("%d GM_xmlhttpRequest calls, want 1", n)
	}
	for _, want := range []string{"anonymous: true", "url: LOOM + path", "{ url: url }", "'/api/library/items'"} {
		if !strings.Contains(script, want) {
			t.Errorf("script lacks %q", want)
		}
	}
	for _, bad := range []string{"document.cookie", "innerHTML", "outerHTML", "fetch(", "eval(", "new Function", "@require"} {
		if strings.Contains(script, bad) {
			t.Errorf("script contains %q", bad)
		}
	}
}
