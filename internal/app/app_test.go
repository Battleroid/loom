package app_test

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/synckey"
	"github.com/Battleroid/loom/internal/testutil"
	"github.com/Battleroid/loom/internal/tickets"
	"github.com/Battleroid/loom/internal/web"
)

func postForm(t *testing.T, s *testutil.Server, c *http.Client, path string, form url.Values, accept string) (*http.Response, string) {
	t.Helper()
	req := s.Request(t, "POST", path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	return testutil.Do(t, c, req)
}

func get(t *testing.T, s *testutil.Server, c *http.Client, path string) (*http.Response, string) {
	t.Helper()
	return testutil.Do(t, c, s.Request(t, "GET", path, nil))
}

// Every route declares an access level, and the routes the contract lists exist.
func TestRoutesDeclareAccess(t *testing.T) {
	s := testutil.NewServer(t, testutil.Env("DEV_WS_PROXY", "http://127.0.0.1:1"))
	have := map[string]web.Access{}
	for _, r := range s.App.Routes() {
		if r.Access.String() == "unset" {
			t.Errorf("%s has no access", r.Pattern)
		}
		have[r.Pattern] = r.Access
	}
	want := map[string]web.Access{
		"GET /login": web.AccessPublic, "POST /login": web.AccessPublic, "POST /logout": web.AccessPublic,
		"GET /auth/oidc/start": web.AccessPublic, "GET /auth/oidc/callback": web.AccessPublic,
		"GET /{$}": web.AccessUser, "POST /api/projects": web.AccessUser, "POST /api/projects/{p}/boards": web.AccessUser,
		"GET /b/{id}": web.AccessBoard, "POST /api/boards/{id}/ticket": web.AccessBoard,
		"GET /healthz": web.AccessPublic, "GET /ws/{board}": web.AccessPublic,
	}
	for p, a := range want {
		if got, ok := have[p]; !ok || got != a {
			t.Errorf("%s: %v (registered %v), want %v", p, got, ok, a)
		}
	}
}

var boardLinkRE = regexp.MustCompile(`href="/b/([a-z2-7]{16})" data-board-link data-board-id="([a-z2-7]{16})"`)

// The whole M0 flow: home, create a project and a board, open the board,
// fetch a ticket.
func TestProjectBoardTicketFlow(t *testing.T) {
	s := testutil.NewServer(t)
	ann := s.CreateUser(t, "ann", auth.RoleUser)
	c := s.SignIn(t, ann.ID)

	res, body := get(t, s, c, "/")
	if res.StatusCode != 200 || !strings.Contains(body, `data-form="new-project"`) || !strings.Contains(body, "No projects yet") {
		t.Fatalf("home: %d", res.StatusCode)
	}
	if csp := res.Header.Get("Content-Security-Policy"); csp != web.NewCSP(s.URL, "wss://"+strings.TrimPrefix(s.URL, "https://")) {
		t.Errorf("csp %q", csp)
	}
	// A plain form post redirects back; fetch with Accept JSON gets JSON.
	res, _ = postForm(t, s, c, "/api/projects", url.Values{"name": {"Spring  shoot"}}, "")
	if res.StatusCode != http.StatusSeeOther || !strings.HasPrefix(res.Header.Get("Location"), "/#p-") {
		t.Fatalf("create project (form): %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	res, body = postForm(t, s, c, "/api/projects", url.Values{"name": {"Spring shoot"}}, "application/json")
	var proj struct{ ID, Slug, Name string }
	if res.StatusCode != http.StatusCreated || json.Unmarshal([]byte(body), &proj) != nil || proj.Slug != "spring-shoot-2" || proj.Name != "Spring shoot" {
		t.Fatalf("create project (json): %d %s", res.StatusCode, body)
	}
	if res, body := postForm(t, s, c, "/api/projects", url.Values{"name": {"   "}}, "application/json"); res.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body, `"error"`) {
		t.Errorf("empty name: %d %s", res.StatusCode, body)
	}
	req := s.Request(t, "POST", "/api/projects/"+proj.ID+"/boards", strings.NewReader(`{"name":"Moodboard"}`))
	req.Header.Set("Content-Type", "application/json")
	res, body = testutil.Do(t, c, req)
	var board struct{ ID, ProjectID, URL string }
	if res.StatusCode != http.StatusCreated || json.Unmarshal([]byte(body), &board) != nil || board.ProjectID != proj.ID || board.URL != "/b/"+board.ID {
		t.Fatalf("create board: %d %s", res.StatusCode, body)
	}

	_, body = get(t, s, c, "/")
	if !strings.Contains(body, `data-project-id="`+proj.ID+`"`) || !strings.Contains(body, `data-form="new-board"`) {
		t.Error("project section missing")
	}
	m := boardLinkRE.FindStringSubmatch(body)
	if m == nil || m[1] != board.ID || m[2] != board.ID {
		t.Fatalf("no board link for %s", board.ID)
	}

	res, body = get(t, s, c, "/b/"+board.ID)
	if res.StatusCode != 200 {
		t.Fatalf("board page: %d", res.StatusCode)
	}
	for _, want := range []string{
		`id="board-chrome"`, `id="canvas-root" data-board="` + board.ID + `" data-role="owner" data-name="Moodboard" data-user="`,
		"data-theme-switch",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("board page lacks %q", want)
		}
	}
	// The bundle is optional (gitignored): without it the page says so and loads no script.
	built := strings.Contains(body, `<script type="module" src="/static/canvas/canvas.js?v=`)
	if notice := strings.Contains(body, "The canvas is not built"); built == notice {
		t.Errorf("canvas script %v, missing-bundle notice %v", built, notice)
	}
	um := regexp.MustCompile(`data-user="([^"]*)"`).FindStringSubmatch(body)
	var user map[string]string
	if um == nil || json.Unmarshal([]byte(htmlUnescape(um[1])), &user) != nil || user["id"] != ann.ID || user["name"] != "ann" || user["color"] != tickets.Color(ann.ID) {
		t.Errorf("data-user %v", um)
	}

	res, body = testutil.Do(t, c, s.Request(t, "POST", "/api/boards/"+board.ID+"/ticket", nil))
	var tr struct {
		Ticket, WS, Role string
		User             map[string]string
	}
	if res.StatusCode != 200 || json.Unmarshal([]byte(body), &tr) != nil {
		t.Fatalf("ticket: %d %s", res.StatusCode, body)
	}
	if tr.WS != "/ws/"+board.ID || tr.Role != "owner" || tr.User["id"] != ann.ID || tr.User["color"] == "" {
		t.Errorf("ticket response %+v", tr)
	}
	claims, err := tickets.Verify(synckey.Ticket([]byte(testutil.SyncSecret)), tr.Ticket, time.Now())
	if err != nil || claims.B != board.ID || claims.U != ann.ID || claims.L != "" || claims.R != "owner" || claims.N != "ann" || claims.C != tr.User["color"] {
		t.Errorf("ticket claims %+v %v", claims, err)
	}

	// Someone else: 403 on page and ticket, 403 adding a board.
	bob := s.CreateUser(t, "bob", auth.RoleUser)
	cb := s.SignIn(t, bob.ID)
	if res, _ := get(t, s, cb, "/b/"+board.ID); res.StatusCode != http.StatusForbidden {
		t.Errorf("bob board page: %d", res.StatusCode)
	}
	if res, body := testutil.Do(t, cb, s.Request(t, "POST", "/api/boards/"+board.ID+"/ticket", nil)); res.StatusCode != http.StatusForbidden || !strings.Contains(body, `"error"`) {
		t.Errorf("bob ticket: %d %s", res.StatusCode, body)
	}
	if res, _ := postForm(t, s, cb, "/api/projects/"+proj.ID+"/boards", url.Values{"name": {"x"}}, "application/json"); res.StatusCode != http.StatusForbidden {
		t.Errorf("bob add board: %d", res.StatusCode)
	}
	if _, body := get(t, s, cb, "/"); strings.Contains(body, proj.ID) {
		t.Error("bob sees ann's project")
	}
	// An admin is owner everywhere.
	root := s.CreateUser(t, "root", auth.RoleAdmin)
	if res, body := testutil.Do(t, s.SignIn(t, root.ID), s.Request(t, "POST", "/api/boards/"+board.ID+"/ticket", nil)); res.StatusCode != 200 || !strings.Contains(body, `"role":"owner"`) {
		t.Errorf("admin ticket: %d %s", res.StatusCode, body)
	}
	// Anonymous: the page sends to sign-in; the ticket is a 401.
	anon := s.Client()
	if res, _ := get(t, s, anon, "/b/"+board.ID); res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/login?next=%2Fb%2F"+board.ID {
		t.Errorf("anonymous board page: %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	if res, _ := testutil.Do(t, anon, s.Request(t, "POST", "/api/boards/"+board.ID+"/ticket", nil)); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("anonymous ticket: %d", res.StatusCode)
	}
	// Unknown and deleted boards are 404.
	if _, err := s.App.DB.W.Exec(`UPDATE boards SET deleted_at = 1 WHERE id = ?`, board.ID); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{board.ID, "aaaaaaaaaaaaaaaa"} {
		if res, _ := get(t, s, c, "/b/"+id); res.StatusCode != http.StatusNotFound {
			t.Errorf("page %s: %d", id, res.StatusCode)
		}
		if res, _ := testutil.Do(t, c, s.Request(t, "POST", "/api/boards/"+id+"/ticket", nil)); res.StatusCode != http.StatusNotFound {
			t.Errorf("ticket %s: %d", id, res.StatusCode)
		}
	}
	// CSRF: a cross-site ticket request is refused.
	req = s.Request(t, "POST", "/api/projects", strings.NewReader("name=x"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.Header.Set("Origin", "https://evil.example")
	if res, _ := testutil.Do(t, c, req); res.StatusCode != http.StatusForbidden {
		t.Errorf("cross-site create: %d", res.StatusCode)
	}
}

func htmlUnescape(s string) string {
	return strings.NewReplacer("&#34;", `"`, "&quot;", `"`, "&amp;", "&", "&lt;", "<", "&gt;", ">", "&#39;", "'").Replace(s)
}

// The internal API answers on its own listener with the bearer, and not at
// all on the public one.
func TestInternalAPIRoundTrip(t *testing.T) {
	s := testutil.NewServer(t)
	ann := s.CreateUser(t, "ann", auth.RoleUser)
	c := s.SignIn(t, ann.ID)
	_, body := postForm(t, s, c, "/api/projects", url.Values{"name": {"P"}}, "application/json")
	var p struct{ ID string }
	_ = json.Unmarshal([]byte(body), &p)
	_, body = postForm(t, s, c, "/api/projects/"+p.ID+"/boards", url.Values{"name": {"B"}}, "application/json")
	var b struct{ ID string }
	_ = json.Unmarshal([]byte(body), &b)

	bearer := synckey.Bearer([]byte(testutil.SyncSecret))
	call := func(method, path, body string) (int, string) {
		req, _ := http.NewRequest(method, s.Internal.URL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+bearer)
		res, err := s.Internal.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		out, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(out)
	}
	if code, body := call("GET", "/internal/docs/"+b.ID, ""); code != 200 || body != `{"snapshot":null,"snapshotSeq":0,"updates":[]}`+"\n" {
		t.Fatalf("load new board: %d %s", code, body)
	}
	enc := base64.StdEncoding.EncodeToString
	if code, body := call("POST", "/internal/docs/"+b.ID+"/updates", `{"updates":["`+enc([]byte("a"))+`","`+enc([]byte("b"))+`"]}`); code != 200 || body != `{"seqs":[1,2]}`+"\n" {
		t.Fatalf("updates: %d %s", code, body)
	}
	if code, _ := call("PUT", "/internal/docs/"+b.ID+"/snapshot", `{"coversSeq":2,"state":"`+enc([]byte("S"))+`","projection":{"schema":1,"meta":{"schema":1},"nodes":{},"edges":{}},"refs":{"media":[],"unfurls":[]}}`); code != 204 {
		t.Fatalf("snapshot: %d", code)
	}
	if code, body := call("GET", "/internal/docs/"+b.ID, ""); code != 200 || !strings.Contains(body, `"snapshot":"`+enc([]byte("S"))+`","snapshotSeq":2,"updates":[]`) {
		t.Fatalf("load after snapshot: %d %s", code, body)
	}
	if code, _ := call("GET", "/internal/healthz", ""); code != 200 {
		t.Errorf("internal healthz: %d", code)
	}
	// Not on the public listener, whatever the credentials: the sync
	// bearer is not an API key (401), and with a session cookie as well it
	// is refused before routing (400, docs/api.md).
	req := s.Request(t, "GET", "/internal/docs/"+b.ID, nil)
	req.Header.Set("Authorization", "Bearer "+bearer)
	if res, _ := testutil.Do(t, c, req); res.StatusCode != http.StatusBadRequest {
		t.Errorf("internal API on the public listener, with a cookie: %d", res.StatusCode)
	}
	req = s.Request(t, "GET", "/internal/docs/"+b.ID, nil)
	req.Header.Set("Authorization", "Bearer "+bearer)
	if res, _ := testutil.Do(t, s.Client(), req); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("internal API on the public listener: %d", res.StatusCode)
	}
	// A session cookie alone is not a credential on the internal listener.
	ireq, _ := http.NewRequest("GET", s.Internal.URL+"/internal/docs/"+b.ID, nil)
	ireq.AddCookie(&http.Cookie{Name: s.App.Accounts.SessionCookie(), Value: "x"})
	if res, err := s.Internal.Client().Do(ireq); err != nil || res.StatusCode != http.StatusUnauthorized {
		t.Errorf("cookie on internal: %v %v", res.StatusCode, err)
	}
}

func TestHealthz(t *testing.T) {
	s := testutil.NewServer(t)
	res, body := get(t, s, s.Client(), "/healthz")
	if res.StatusCode != 200 || body != "ok\n" {
		t.Fatalf("healthz %d %q", res.StatusCode, body)
	}
}

// The dev proxy carries a WebSocket upgrade through the full middleware
// chain (a wrapper that hid Hijack would break it), and the request log
// carries neither the path nor the ticket.
func TestDevWSProxyUpgrade(t *testing.T) {
	var gotPath, gotQuery, gotOrigin string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery, gotOrigin = r.URL.Path, r.URL.RawQuery, r.Header.Get("Origin")
		if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			http.Error(w, "no upgrade", 400)
			return
		}
		conn, brw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = brw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
		_ = brw.Flush()
		buf := make([]byte, 4)
		if _, err := io.ReadFull(brw, buf); err == nil {
			_, _ = conn.Write(buf) // echo
		}
	}))
	t.Cleanup(backend.Close)
	var logs syncBuffer
	s := testutil.NewServer(t, testutil.Env("DEV_WS_PROXY", backend.URL), testutil.LogTo(&logs))

	u, _ := url.Parse(s.URL)
	conn, err := tls.Dial("tcp", u.Host, &tls.Config{InsecureSkipVerify: true}) // #nosec G402 -- the test server's own certificate
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	const ticket = "SECRET-TICKET-VALUE"
	_, _ = io.WriteString(conn, "GET /ws/aaaabbbbccccdddd?t="+ticket+" HTTP/1.1\r\nHost: "+u.Host+"\r\nOrigin: "+s.URL+
		"\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n\r\n")
	br := bufio.NewReader(conn)
	res, err := http.ReadResponse(br, nil)
	if err != nil || res.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("upgrade: %v %v", res, err)
	}
	_, _ = io.WriteString(conn, "ping")
	echo := make([]byte, 4)
	if _, err := io.ReadFull(br, echo); err != nil || string(echo) != "ping" {
		t.Fatalf("echo %q %v", echo, err)
	}
	_ = conn.Close()
	if gotPath != "/ws/aaaabbbbccccdddd" || gotQuery != "t="+ticket || gotOrigin != s.URL {
		t.Errorf("backend saw %q %q %q", gotPath, gotQuery, gotOrigin)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(logs.String(), "GET /ws/{board}") && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(logs.String(), "GET /ws/{board}") {
		t.Errorf("no request log for the socket:\n%s", logs.String())
	}
	if strings.Contains(logs.String(), ticket) || strings.Contains(logs.String(), "aaaabbbbccccdddd") {
		t.Errorf("the log carries the ticket or path:\n%s", logs.String())
	}
}

// No log line carries the setup token except the one announcement, and
// using the link doesn't log it again.
func TestSetupTokenLoggedOnce(t *testing.T) {
	var logs syncBuffer
	s := testutil.NewServer(t, testutil.LogTo(&logs))
	if err := s.App.AnnounceSetup(t.Context()); err != nil {
		t.Fatal(err)
	}
	link, _, _ := s.App.Accounts.SetupURL(t.Context())
	token := link[strings.Index(link, "token=")+len("token="):]
	if n := strings.Count(logs.String(), token); n != 1 {
		t.Fatalf("token logged %d times", n)
	}
	get(t, s, s.Client(), "/setup?token="+token)
	if n := strings.Count(logs.String(), token); n != 1 {
		t.Errorf("token logged %d times after a request", n)
	}
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

var _ net.Conn = (*tls.Conn)(nil)

// Request lines carry the client address: behind a trusted proxy the
// X-Forwarded-For address, else the peer; the internal listener logs the
// sidecar's address too (never "invalid IP").
func TestRequestLogClientAddress(t *testing.T) {
	var logs syncBuffer
	s := testutil.NewServer(t, testutil.Env("TRUSTED_PROXIES", "127.0.0.1/32,::1/128"), testutil.LogTo(&logs))
	req := s.Request(t, "GET", "/healthz", nil)
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	testutil.Do(t, s.Client(), req)
	res, err := http.Get(s.Internal.URL + "/internal/healthz")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	out := logs.String()
	if !strings.Contains(out, "ip=203.0.113.9") {
		t.Errorf("forwarded address not logged:\n%s", out)
	}
	if strings.Contains(out, "invalid IP") {
		t.Errorf("a request logged without an address:\n%s", out)
	}
	if !strings.Contains(out, "listener=internal") || !regexp.MustCompile(`listener=internal .*ip=(127\.0\.0\.1|::1)`).MatchString(out) {
		t.Errorf("internal request address:\n%s", out)
	}
}
