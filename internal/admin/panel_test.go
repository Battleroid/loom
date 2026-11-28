package admin_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/auth/oidctest"
	"github.com/Battleroid/loom/internal/mail"
	"github.com/Battleroid/loom/internal/testutil"
)

func TestPanelPagesAdminOnly(t *testing.T) {
	s := server(t)
	root := s.CreateUser(t, "root", auth.RoleAdmin)
	ann := s.CreateUser(t, "ann", auth.RoleUser)
	rc, ac := s.SignIn(t, root.ID), s.SignIn(t, ann.ID)
	for _, p := range []string{"/admin", "/admin/users", "/admin/invites", "/admin/audit", "/admin/sso"} {
		if res, _ := testutil.Do(t, ac, s.Request(t, "GET", p, nil)); res.StatusCode != http.StatusForbidden {
			t.Errorf("%s as a user: %d", p, res.StatusCode)
		}
		res, body := testutil.Do(t, rc, s.Request(t, "GET", p, nil))
		if res.StatusCode != http.StatusOK || !strings.Contains(body, "data-admin-nav") || !strings.Contains(body, `aria-current="page"`) {
			t.Errorf("%s as admin: %d", p, res.StatusCode)
		}
	}
	for _, p := range []string{"/api/admin/audit", "/api/admin/mail/test", "/api/admin/sso/test"} {
		method := "POST"
		if strings.HasPrefix(p, "/api/admin/audit") {
			method = "GET"
		}
		if st := call(t, s, ac, method, p, nil, nil); st != http.StatusForbidden {
			t.Errorf("%s as a user: %d", p, st)
		}
	}
	_, body := testutil.Do(t, rc, s.Request(t, "GET", "/admin", nil))
	for _, want := range []string{`data-count="users"`, `data-admin-version`, `data-admin-mail="off"`, "passwords only"} {
		if !strings.Contains(body, want) {
			t.Errorf("overview lacks %s", want)
		}
	}
	if strings.Contains(body, "data-mail-test") {
		t.Error("test email button without SMTP")
	}
	if st := call(t, s, rc, "POST", "/api/admin/mail/test", nil, nil); st != http.StatusConflict {
		t.Errorf("test email without SMTP: %d", st)
	}
}

// The New user dialog uses the kit's field and choice markup: the admin
// box sits in a label.pb-choice beside its text, and no label is itself a
// pb-check (that drew a second, stray box).
func TestNewUserDialogMarkup(t *testing.T) {
	s := server(t)
	root := s.CreateUser(t, "root", auth.RoleAdmin)
	_, body := testutil.Do(t, s.SignIn(t, root.ID), s.Request(t, "GET", "/admin/users", nil))
	if strings.Contains(body, `<label class="pb-check"`) {
		t.Error("a label styled as a checkbox")
	}
	if !strings.Contains(body, `<label class="pb-choice" data-user-admin-choice><input type="checkbox" class="pb-check" name="admin"`) {
		t.Error("admin checkbox is not a kit choice")
	}
	if strings.Contains(body, `<p class="pb-field__help">`) {
		t.Error("help line is not the kit's span")
	}
}

func TestTestEmail(t *testing.T) {
	fm := &mail.Fake{}
	s := testutil.NewServer(t, testutil.Env("SYNC_INTERNAL_URL", "http://127.0.0.1:1"), testutil.Mail(fm))
	root, err := s.App.Accounts.Store().CreateUser(context.Background(), accounts.NewUser{Username: "root", Email: "root@example.com", Role: auth.RoleAdmin}, accounts.AuditEntry{})
	if err != nil {
		t.Fatal(err)
	}
	nomail := s.CreateUser(t, "nomail", auth.RoleAdmin)
	rc := s.SignIn(t, root.ID)
	if _, body := testutil.Do(t, rc, s.Request(t, "GET", "/admin", nil)); !strings.Contains(body, "data-mail-test") || !strings.Contains(body, `data-admin-mail="on"`) {
		t.Error("no test email button with SMTP")
	}
	var out struct{ To string }
	if st := call(t, s, rc, "POST", "/api/admin/mail/test", nil, &out); st != 200 || out.To != "root@example.com" {
		t.Fatalf("test email: %d %+v", st, out)
	}
	if sent := fm.Sent(); len(sent) != 1 || sent[0].To[0] != "root@example.com" || !strings.Contains(sent[0].Subject+sent[0].Text, "test") {
		t.Errorf("sent %+v", fm.Sent())
	}
	if st := call(t, s, s.SignIn(t, nomail.ID), "POST", "/api/admin/mail/test", nil, nil); st != http.StatusConflict {
		t.Errorf("admin without an address: %d", st)
	}
	fm.FailWith(errors.New("dial tcp: refused"))
	if st := call(t, s, rc, "POST", "/api/admin/mail/test", nil, nil); st != http.StatusBadGateway {
		t.Errorf("failing sender: %d", st)
	}
	var n int
	_ = s.App.DB.R.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'mail.test'`).Scan(&n)
	if n != 2 {
		t.Errorf("mail.test audited %d times", n)
	}
}

type auditEntries struct {
	Entries []struct {
		ID                         int64
		Action, Actor, TargetLabel string
	}
	Older, Newer int64
}

func TestAuditFilters(t *testing.T) {
	s := server(t)
	root := s.CreateUser(t, "root", auth.RoleAdmin)
	ann := s.CreateUser(t, "ann", auth.RoleUser)
	rc := s.SignIn(t, root.ID)
	ctx := context.Background()
	st := s.App.Accounts.Store()
	write := func(actor, action, target string) {
		if err := st.Audit(ctx, accounts.AuditEntry{ActorUserID: actor, Action: action, Target: target, IP: "192.0.2.7"}); err != nil {
			t.Fatal(err)
		}
	}
	write(root.ID, "auth.login", "user:"+root.ID)
	write(ann.ID, "auth.login", "user:"+ann.ID)
	write("", "auth.login_failed", "")
	write(root.ID, "user.disable", "user:"+ann.ID)
	write(root.ID, "invite.create", "invite:aaaaaaaaaaaaaaaa")
	// One old entry, to filter by date.
	if _, err := s.App.DB.W.Exec(`INSERT INTO audit_log (at, actor_user_id, action, target, details) VALUES (?, ?, 'board.delete', 'board:x', '{}')`,
		time.Date(2024, 3, 1, 12, 0, 0, 0, time.UTC).UnixMilli(), root.ID); err != nil {
		t.Fatal(err)
	}

	get := func(q string) auditEntries {
		t.Helper()
		var out auditEntries
		if code := call(t, s, rc, "GET", "/api/admin/audit"+q, nil, &out); code != 200 {
			t.Fatalf("%s: %d", q, code)
		}
		return out
	}
	actions := func(a auditEntries) string {
		var xs []string
		for _, e := range a.Entries {
			xs = append(xs, e.Action)
		}
		return strings.Join(xs, ",")
	}
	all := get("")
	if len(all.Entries) < 6 || all.Entries[0].ID < all.Entries[1].ID {
		t.Fatalf("all: %s", actions(all))
	}
	if got := actions(get("?actor=ann")); got != "auth.login" {
		t.Errorf("actor ann: %s", got)
	}
	if got := actions(get("?actor=-&action=auth")); got != "auth.login_failed" {
		t.Errorf("system auth: %s", got)
	}
	if got := actions(get("?action=auth.*&actor=root")); got != "auth.login" {
		t.Errorf("root auth: %s", got)
	}
	if got := actions(get("?action=user.disable")); got != "user.disable" {
		t.Errorf("exact action: %s", got)
	}
	if got := actions(get("?from=2024-03-01&to=2024-03-01")); got != "board.delete" {
		t.Errorf("one day: %s", got)
	}
	if got := actions(get("?to=2024-12-31")); got != "board.delete" {
		t.Errorf("before: %s", got)
	}
	if got := get("?actor=nobody"); len(got.Entries) != 0 {
		t.Errorf("unknown actor: %+v", got)
	}
	if code := call(t, s, rc, "GET", "/api/admin/audit?from=yesterday", nil, nil); code != http.StatusUnprocessableEntity {
		t.Errorf("bad date: %d", code)
	}
	dis := get("?action=user.disable")
	if dis.Entries[0].TargetLabel != "@ann" || dis.Entries[0].Actor != "root" {
		t.Errorf("labels: %+v", dis.Entries[0])
	}

	// Paging: two at a time, older then back to newer.
	p1 := get("?limit=2")
	if len(p1.Entries) != 2 || p1.Older == 0 || p1.Newer != 0 {
		t.Fatalf("page 1: %+v", p1)
	}
	p2 := get("?limit=2&before=" + itoa(p1.Older))
	if len(p2.Entries) != 2 || p2.Entries[0].ID >= p1.Entries[1].ID || p2.Newer == 0 {
		t.Fatalf("page 2: %+v", p2)
	}
	back := get("?limit=2&after=" + itoa(p2.Newer))
	if actions(back) != actions(p1) || back.Newer != 0 {
		t.Errorf("back: %s vs %s (newer %d)", actions(back), actions(p1), back.Newer)
	}
	// Paging keeps the filter.
	lf := get("?limit=1&actor=root")
	if lf.Older == 0 {
		t.Fatal("no older page for root")
	}
	if next := get("?limit=1&actor=root&before=" + itoa(lf.Older)); len(next.Entries) != 1 || next.Entries[0].Actor != "root" {
		t.Errorf("filtered page 2: %+v", next)
	}

	// The page renders the same filters and the pager.
	res, body := testutil.Do(t, rc, s.Request(t, "GET", "/admin/audit?actor=root&limit=1", nil))
	if res.StatusCode != 200 || !strings.Contains(body, "data-audit-older") || !strings.Contains(body, `href="/admin/audit?actor=root&amp;before=`) || strings.Count(body, `"atIso":`) != 1 || !strings.Contains(body, `data-dt data-name="audit"`) {
		t.Errorf("audit page %d", res.StatusCode)
	}
	if _, body := testutil.Do(t, rc, s.Request(t, "GET", "/admin/audit?actor=nobody", nil)); !strings.Contains(body, "No account is called nobody.") {
		t.Error("unknown actor not explained")
	}
}

// The key events land in the log, written by the packages that own them.
func TestAuditKeyEvents(t *testing.T) {
	s := server(t)
	root := s.CreateUser(t, "root", auth.RoleAdmin)
	ann := s.CreateUser(t, "ann", auth.RoleUser)
	rc := s.SignIn(t, root.ID)
	if code := call(t, s, rc, "PATCH", "/api/admin/users/"+ann.ID, map[string]string{"role": "admin"}, nil); code != 200 {
		t.Fatal(code)
	}
	if code := call(t, s, rc, "PATCH", "/api/admin/users/"+ann.ID, map[string]string{"status": "disabled"}, nil); code != 200 {
		t.Fatal(code)
	}
	var p struct{ ID string }
	if code := call(t, s, rc, "POST", "/api/projects", map[string]string{"name": "Shoot"}, &p); code != 201 {
		t.Fatal(code)
	}
	if res, _ := testutil.Do(t, rc, s.Request(t, "GET", "/api/projects/"+p.ID+"/export", nil)); res.StatusCode != 200 {
		t.Fatalf("export %d", res.StatusCode)
	}
	if res, _ := testutil.Do(t, rc, s.Request(t, "GET", "/api/projects/"+p.ID+"/export?check=1", nil)); res.StatusCode != 204 {
		t.Fatalf("export check %d", res.StatusCode)
	}
	var out auditEntries
	call(t, s, rc, "GET", "/api/admin/audit", nil, &out)
	seen := map[string]int{}
	for _, e := range out.Entries {
		seen[e.Action]++
	}
	for _, a := range []string{"user.role_change", "user.disable", "project.create", "project.export"} {
		if seen[a] == 0 {
			t.Errorf("%s not logged (%v)", a, seen)
		}
	}
	if seen["project.export"] != 1 {
		t.Errorf("export check was logged: %d", seen["project.export"])
	}
}

func TestSSOPage(t *testing.T) {
	s := server(t)
	root := s.CreateUser(t, "root", auth.RoleAdmin)
	rc := s.SignIn(t, root.ID)
	_, body := testutil.Do(t, rc, s.Request(t, "GET", "/admin/sso", nil))
	if !strings.Contains(body, `data-sso-status="off"`) || strings.Contains(body, "data-sso-test") || !strings.Contains(body, s.URL+"/auth/oidc/callback") {
		t.Error("unconfigured SSO page")
	}
	if code := call(t, s, rc, "POST", "/api/admin/sso/test", nil, nil); code != http.StatusConflict {
		t.Errorf("test without SSO: %d", code)
	}

	p := oidctest.New(t)
	s = testutil.NewServer(t, testutil.Env("SYNC_INTERNAL_URL", "http://127.0.0.1:1"),
		testutil.OIDCClient(p.Client()),
		testutil.Env("OIDC_ISSUER", p.URL),
		testutil.Env("OIDC_CLIENT_ID", p.ClientID),
		testutil.Env("OIDC_CLIENT_SECRET", p.ClientSecret),
		testutil.Env("OIDC_NAME", "Gitea"),
		testutil.Env("OIDC_ALLOWED_GROUPS", "staff,art"),
		testutil.Env("OIDC_ADMIN_GROUPS", "ops"))
	root = s.CreateUser(t, "root", auth.RoleAdmin)
	rc = s.SignIn(t, root.ID)
	_, body = testutil.Do(t, rc, s.Request(t, "GET", "/admin/sso", nil))
	for _, want := range []string{`data-sso-status="on"`, p.URL, p.ClientID, "set (not shown)", ">staff<", ">ops<", "data-sso-test", "gitea-sso.md"} {
		if !strings.Contains(body, want) {
			t.Errorf("SSO page lacks %q", want)
		}
	}
	if strings.Contains(body, p.ClientSecret) {
		t.Fatal("the client secret is on the page")
	}
	var d struct {
		OK        bool
		Via       string
		Issuer    string
		Error     string
		Endpoints map[string]string
	}
	if code := call(t, s, rc, "POST", "/api/admin/sso/test", nil, &d); code != 200 || !d.OK || d.Via != "direct" || d.Endpoints["token_endpoint"] == "" {
		t.Errorf("discovery: %d %+v", code, d)
	}
	var n int
	_ = s.App.DB.R.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'sso.discovery_test'`).Scan(&n)
	if n != 1 {
		t.Errorf("discovery test audited %d times", n)
	}
}
func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// The table's JSON block: one row per entry, with the expansion's details
// humanised and the raw JSON kept for the toggle.
func TestAuditTableDetails(t *testing.T) {
	s := server(t)
	root := s.CreateUser(t, "root", auth.RoleAdmin)
	ann := s.CreateUser(t, "ann", auth.RoleUser)
	rc := s.SignIn(t, root.ID)
	st := s.App.Accounts.Store()
	ctx := context.Background()
	for _, e := range []accounts.AuditEntry{
		{ActorUserID: root.ID, IP: "192.0.2.7", Action: "invite.create", Target: "invite:aaaaaaaaaaaaaaaa",
			Details: map[string]any{"kind": "link", "role": "user", "expiresIn": 604800, "email": "dee@example.com"}},
		{ActorUserID: ann.ID, IP: "192.0.2.8", Action: "auth.login", Target: "user:" + ann.ID, Details: map[string]any{"method": "password+totp"}},
		{Action: "user.password_reset", Target: "user:" + ann.ID, Details: map[string]any{"via": "cli", "mustChange": true, "user": ann.ID}},
	} {
		if err := st.Audit(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	_, body := testutil.Do(t, rc, s.Request(t, "GET", "/admin/audit", nil))
	i := strings.Index(body, `<script type="application/json" data-audit-json>`)
	if i < 0 {
		t.Fatal("no table JSON")
	}
	js := body[i+len(`<script type="application/json" data-audit-json>`):]
	js = js[:strings.Index(js, "</script>")]
	var tbl struct {
		Columns []struct{ Key string }
		Rows    []struct {
			Action, Actor, Name, Target, IP, Status, Raw string
			Detail                                       map[string]string
		}
	}
	if err := json.Unmarshal([]byte(js), &tbl); err != nil {
		t.Fatalf("table JSON: %v\n%s", err, js)
	}
	var cols []string
	for _, c := range tbl.Columns {
		cols = append(cols, c.Key)
	}
	if strings.Join(cols, ",") != "at,actor,action,target,ip" {
		t.Errorf("columns %v: no raw details column", cols)
	}
	byAction := map[string]int{}
	for i, r := range tbl.Rows {
		byAction[r.Action] = i
	}
	inv := tbl.Rows[byAction["invite.create"]]
	if inv.Actor != "@root" || inv.Detail["Expires in"] != "7 days" || inv.Detail["Role"] != "user" || inv.Detail["Email"] != "dee@example.com" ||
		inv.Detail["Kind"] != "link" || inv.Detail["IP address"] != "192.0.2.7" || !strings.Contains(inv.Raw, `"expiresIn": 604800`) {
		t.Errorf("invite.create row %+v", inv)
	}
	login := tbl.Rows[byAction["auth.login"]]
	if login.Detail["Method"] != "password + authenticator app" || login.Target != "@ann" || login.Detail["Target"] != "@ann (user:"+ann.ID+")" || login.Status != "ok" {
		t.Errorf("auth.login row %+v", login)
	}
	cli := tbl.Rows[byAction["user.password_reset"]]
	if cli.Actor != "system" || cli.Name != "" || cli.IP != "—" || cli.Detail["Via"] != "command line" || cli.Detail["Must change password"] != "yes" || cli.Detail["User"] != "@ann" {
		t.Errorf("user.password_reset row %+v", cli)
	}
	if strings.Contains(body, "{&#34;") {
		t.Error("raw JSON escaped into the page as text")
	}
}

// The overview's recent activity is a compact feed: the newest ten entries, each with a scope token for its action
// (red for removals), the actor and the time linking into the audit log, and neither an IP nor an old badge.
func TestOverviewRecentActivity(t *testing.T) {
	s := server(t)
	root := s.CreateUser(t, "root", auth.RoleAdmin)
	rc := s.SignIn(t, root.ID)
	st := s.App.Accounts.Store()
	ctx := context.Background()
	for i := 0; i < 12; i++ {
		if err := st.Audit(ctx, accounts.AuditEntry{ActorUserID: root.ID, IP: "192.0.2.77", Action: "invite.create", Target: "invite:aaaaaaaaaaaaaaaa"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, e := range []accounts.AuditEntry{
		{Action: "board.delete", Target: "board:bbbbbbbbbbbbbbbb"},
		{Action: "auth.login_failed", Details: map[string]any{"username": "x"}},
	} {
		if err := st.Audit(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	_, body := testutil.Do(t, rc, s.Request(t, "GET", "/admin", nil))
	if n := strings.Count(body, "data-recent-row"); n != 10 {
		t.Errorf("recent rows: %d, want 10", n)
	}
	for _, want := range []string{
		`<b>invite</b><span>create</span>`,                                // the scope token, as admin.js draws it
		`pb-scope loom-audit__scope pb-scope--admin" data-access="write"`, // a removal is red
		`<b>auth</b><span>login failed</span>`,                            // underscores read as spaces
		`href="/admin/audit?actor=-"`,                                     // system: entries with no actor
		`href="/admin/audit?actor=root"`,                                  // an actor's entries
		`href="/admin/audit?action=board.delete&amp;actor=-&amp;from=`,    // one entry: its action, actor and day
		`class="pb-reltime" datetime=`,                                    // relative once the kit runs
		`class="pb-avatar pb-avatar--sm loom-avatar" data-avatar data-name="root"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("overview lacks %s", want)
		}
	}
	for _, bad := range []string{"192.0.2.77", `class="pb-badge"`, "data-audit-row"} {
		if strings.Contains(body, bad) {
			t.Errorf("overview has %s", bad)
		}
	}
}
