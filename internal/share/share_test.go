package share_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Battleroid/loom/internal/access"
	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/db"
	"github.com/Battleroid/loom/internal/syncclient"
	"github.com/Battleroid/loom/internal/synckey"
	"github.com/Battleroid/loom/internal/testutil"
	"github.com/Battleroid/loom/internal/tickets"
)

// fakeSync is the sidecar's internal API: it records kicks.
type fakeSync struct {
	mu    sync.Mutex
	kicks []kickCall
	srv   *httptest.Server
}

type kickCall struct {
	Board string
	syncclient.Kick
}

func newFakeSync(t *testing.T) *fakeSync {
	f := &fakeSync{}
	bearer := "Bearer " + synckey.Bearer([]byte(testutil.SyncSecret))
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != bearer {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/") // internal docs {id} kick
		if len(parts) != 4 || parts[3] != "kick" || r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var k syncclient.Kick
		_ = json.NewDecoder(r.Body).Decode(&k)
		f.mu.Lock()
		f.kicks = append(f.kicks, kickCall{Board: parts[2], Kick: k})
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// take returns and forgets the kicks so far.
func (f *fakeSync) take() []kickCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := f.kicks
	f.kicks = nil
	return k
}

type env struct {
	t    *testing.T
	s    *testutil.Server
	sync *fakeSync
}

func newEnv(t *testing.T, opts ...testutil.Option) *env {
	f := newFakeSync(t)
	s := testutil.NewServer(t, append([]testutil.Option{testutil.Env("SYNC_INTERNAL_URL", f.srv.URL)}, opts...)...)
	s.App.Share.Kicker().SetRecheck(0) // repeats have their own test
	return &env{t: t, s: s, sync: f}
}

// call sends a JSON request and decodes a JSON answer into out (if any).
func (e *env) call(c *http.Client, method, path string, body any, out any) int {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = strings.NewReader(string(b))
	}
	req := e.s.Request(e.t, method, path, rd)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, text := testutil.Do(e.t, c, req)
	if out != nil && text != "" {
		if err := json.Unmarshal([]byte(text), out); err != nil {
			e.t.Fatalf("%s %s: %d %q", method, path, res.StatusCode, text)
		}
	}
	return res.StatusCode
}

func (e *env) project(c *http.Client, name string) string {
	var p struct{ ID string }
	if st := e.call(c, "POST", "/api/projects", map[string]string{"name": name}, &p); st != 201 {
		e.t.Fatalf("project: %d", st)
	}
	return p.ID
}

func (e *env) board(c *http.Client, project, name string) string {
	var b struct{ ID string }
	if st := e.call(c, "POST", "/api/projects/"+project+"/boards", map[string]string{"name": name}, &b); st != 201 {
		e.t.Fatalf("board: %d", st)
	}
	return b.ID
}

type linkOut struct {
	Link struct{ ID string }
	URL  string
}

func (e *env) link(c *http.Client, board, kind string, expiresIn int) linkOut {
	var l linkOut
	if st := e.call(c, "POST", "/api/boards/"+board+"/links", map[string]any{"kind": kind, "expiresIn": expiresIn}, &l); st != 201 {
		e.t.Fatalf("link: %d", st)
	}
	return l
}

// open visits a share link URL with c and returns the status and Location.
func (e *env) open(c *http.Client, link string) (int, string) {
	u, _ := url.Parse(link)
	res, _ := testutil.Do(e.t, c, e.s.Request(e.t, "GET", u.Path, nil))
	return res.StatusCode, res.Header.Get("Location")
}

// join POSTs a share link (the Join button of an edit link page).
func (e *env) join(c *http.Client, link string) (int, string) {
	u, _ := url.Parse(link)
	res, _ := testutil.Do(e.t, c, e.s.Request(e.t, "POST", u.Path, nil))
	return res.StatusCode, res.Header.Get("Location")
}

func (e *env) setMember(c *http.Client, board, user, role string) int {
	return e.call(c, "PUT", "/api/boards/"+board+"/members/"+user, map[string]string{"role": role}, nil)
}

func (e *env) sql(q string, args ...any) {
	e.t.Helper()
	if _, err := e.s.App.DB.W.ExecContext(context.Background(), q, args...); err != nil {
		e.t.Fatal(err)
	}
}

type ticketOut struct {
	Ticket, Role string
	User         struct{ ID, Name, Color string }
}

func (e *env) ticket(c *http.Client, board string) (int, ticketOut, tickets.Claims) {
	var out ticketOut
	st := e.call(c, "POST", "/api/boards/"+board+"/ticket", nil, &out)
	var cl tickets.Claims
	if st == 200 {
		var err error
		if cl, err = tickets.Verify(synckey.Ticket([]byte(testutil.SyncSecret)), out.Ticket, time.Now()); err != nil {
			e.t.Fatalf("ticket: %v", err)
		}
	}
	return st, out, cl
}

// The role × action table: every kind of caller against every kind of
// action on one board, plus the cases that resolve to nothing.
func TestRoleActionTable(t *testing.T) {
	e := newEnv(t)
	s := e.s
	owner := s.CreateUser(t, "owner", auth.RoleUser)
	admin := s.CreateUser(t, "admin", auth.RoleAdmin)
	users := map[string]*accounts.User{}
	for _, n := range []string{"pEditor", "pViewer", "bOwner", "bEditor", "bViewer", "linkEd", "stranger", "guestUser"} {
		users[n] = s.CreateUser(t, n, auth.RoleUser)
	}
	oc := s.SignIn(t, owner.ID)
	proj := e.project(oc, "Shoot")
	board := e.board(oc, proj, "Moodboard")
	other := e.board(oc, proj, "Other")

	e.call(oc, "POST", "/api/projects/"+proj+"/members", map[string]string{"user": "pEditor", "role": "editor"}, nil)
	e.call(oc, "POST", "/api/projects/"+proj+"/members", map[string]string{"user": "pViewer", "role": "viewer"}, nil)
	for n, r := range map[string]string{"bOwner": "owner", "bEditor": "editor", "bViewer": "viewer"} {
		if st := e.call(oc, "POST", "/api/boards/"+board+"/members", map[string]string{"user": n, "role": r}, nil); st != 201 {
			t.Fatalf("add %s: %d", n, st)
		}
	}
	edit := e.link(oc, board, "edit", 0)
	lc := s.SignIn(t, users["linkEd"].ID)
	if st, loc := e.join(lc, edit.URL); st != 303 || loc != "/b/"+board {
		t.Fatalf("edit link: %d %q", st, loc)
	}

	view := e.link(oc, board, "view", 3600)
	guest := s.Client()
	if st, loc := e.open(guest, view.URL); st != 303 || loc != "/b/"+board {
		t.Fatalf("view link: %d %q", st, loc)
	}
	guestUser := s.SignIn(t, users["guestUser"].ID) // signed in, no role of their own
	e.open(guestUser, view.URL)

	revoked := e.link(oc, board, "view", 0)
	revokedGuest := s.Client()
	e.open(revokedGuest, revoked.URL)
	if st := e.call(oc, "DELETE", "/api/boards/"+board+"/links/"+revoked.Link.ID, nil, nil); st != 204 {
		t.Fatalf("revoke: %d", st)
	}
	expired := e.link(oc, board, "view", 60)
	expiredGuest := s.Client()
	e.open(expiredGuest, expired.URL)
	e.sql(`UPDATE share_links SET expires_at = ? WHERE id = ?`, db.Millis(time.Now().Add(-time.Minute)), expired.Link.ID)

	// A cookie for the other board, and a forged one.
	otherLink := e.link(oc, other, "view", 0)
	wrongBoard := s.Client()
	e.open(wrongBoard, otherLink.URL)
	forged := s.Client()

	forged.Jar.SetCookies(mustURL(s.URL+"/b/"), []*http.Cookie{{Name: access.ViewCookieName, Value: strings.Repeat("A", 120), Path: "/b/"}})
	forged.Jar.SetCookies(mustURL(s.URL+"/api/boards/"), []*http.Cookie{{Name: access.ViewCookieName, Value: strings.Repeat("A", 120), Path: "/api/boards/"}})
	if len(forged.Jar.Cookies(mustURL(s.URL+"/b/"+board))) != 1 {
		t.Fatal("forged cookie not in the jar")
	}

	callers := []struct {
		name string
		c    *http.Client
		role access.Role
		anon bool // no session: page redirects to sign in, APIs 401
		dead bool // a view cookie whose link is dead: 403
	}{
		{"project owner", oc, access.Owner, false, false},
		{"site admin", s.SignIn(t, admin.ID), access.Owner, false, false},
		{"project editor", s.SignIn(t, users["pEditor"].ID), access.Editor, false, false},
		{"project viewer", s.SignIn(t, users["pViewer"].ID), access.Viewer, false, false},
		{"board owner", s.SignIn(t, users["bOwner"].ID), access.Owner, false, false},
		{"board editor", s.SignIn(t, users["bEditor"].ID), access.Editor, false, false},
		{"board viewer", s.SignIn(t, users["bViewer"].ID), access.Viewer, false, false},
		{"edit-link editor", lc, access.Editor, false, false},
		{"stranger", s.SignIn(t, users["stranger"].ID), access.None, false, false},
		{"anonymous", s.Client(), access.None, true, false},
		{"view-link guest", guest, access.Viewer, true, false},
		{"signed-in guest", guestUser, access.Viewer, false, false},
		{"revoked link", revokedGuest, access.None, true, true},
		{"expired link", expiredGuest, access.None, true, true},
		{"wrong-board cookie", wrongBoard, access.None, true, false},
		{"forged cookie", forged, access.None, true, false},
	}
	for _, c := range callers {
		// Page.
		res, _ := testutil.Do(t, c.c, s.Request(t, "GET", "/b/"+board, nil))
		want := 200
		switch {
		case c.role != access.None:
		case c.dead, !c.anon:
			want = 403
		default:
			want = 303
		}
		if res.StatusCode != want {
			t.Errorf("%s: page %d, want %d", c.name, res.StatusCode, want)
		}
		// Ticket.
		st, tr, _ := e.ticket(c.c, board)
		want = 200
		switch {
		case c.role != access.None:
		case c.dead, !c.anon:
			want = 403
		default:
			want = 401
		}
		if st != want || (st == 200 && tr.Role != string(c.role)) {
			t.Errorf("%s: ticket %d %q, want %d %q", c.name, st, tr.Role, want, c.role)
		}
		// Owner-only management.
		ownerOnly := []struct{ method, path string }{
			{"GET", "/api/boards/" + board + "/members"},
			{"GET", "/api/boards/" + board + "/links"},
		}
		for _, a := range ownerOnly {
			st := e.call(c.c, a.method, a.path, nil, nil)
			want := 200
			switch {
			case c.anon:
				want = 401
			case c.role != access.Owner:
				want = 403
			}
			if st != want {
				t.Errorf("%s: %s %s %d, want %d", c.name, a.method, a.path, st, want)
			}
		}
		// Rename (owner); a non-owner never gets to change anything.
		st = e.call(c.c, "PATCH", "/api/boards/"+board, map[string]string{"name": "Moodboard"}, nil)
		want = 200
		switch {
		case c.anon:
			want = 401
		case c.role != access.Owner:
			want = 403
		}
		if st != want {
			t.Errorf("%s: rename %d, want %d", c.name, st, want)
		}
	}

	// Project-level: editors add boards, viewers and board-only members don't.
	for name, want := range map[string]int{"pEditor": 201, "pViewer": 403, "bOwner": 403, "stranger": 403} {
		c := s.SignIn(t, users[name].ID)
		if st := e.call(c, "POST", "/api/projects/"+proj+"/boards", map[string]string{"name": "x"}, nil); st != want {
			t.Errorf("%s add board: %d, want %d", name, st, want)
		}
		if st := e.call(c, "PATCH", "/api/projects/"+proj, map[string]string{"name": "y"}, nil); st != 403 {
			t.Errorf("%s rename project: %d", name, st)
		}
	}

	// A deleted board and an archived project resolve to nothing for everyone.
	if st := e.call(oc, "DELETE", "/api/boards/"+other, nil, nil); st != 204 {
		t.Fatalf("delete: %d", st)
	}
	for _, c := range []*http.Client{oc, wrongBoard} {
		if st, _, _ := e.ticket(c, other); st != 404 {
			t.Errorf("deleted board ticket %d", st)
		}
	}
	if st := e.call(oc, "POST", "/api/projects/"+proj+"/archive", nil, nil); st != 204 {
		t.Fatalf("archive: %d", st)
	}
	for _, c := range callers {
		st, _, _ := e.ticket(c.c, board)
		if st == 200 {
			t.Errorf("%s: archived board still gives a ticket", c.name)
		}
	}
	if st, _ := e.open(s.Client(), view.URL); st != 404 {
		t.Errorf("link into an archived project: %d", st)
	}
}

// Ticket identity for each kind of caller.
func TestTicketPrincipals(t *testing.T) {
	e := newEnv(t)
	s := e.s
	owner := s.CreateUser(t, "ann", auth.RoleUser)
	bob := s.CreateUser(t, "bob", auth.RoleUser)
	oc := s.SignIn(t, owner.ID)
	board := e.board(oc, e.project(oc, "P"), "B")
	e.sql(`UPDATE users SET display_name = 'Ann A.' WHERE id = ?`, owner.ID)

	_, tr, cl := e.ticket(oc, board)
	if cl.U != owner.ID || cl.L != "" || cl.R != "owner" || cl.N != "Ann A." || tr.User.Name != "Ann A." || cl.C != tickets.Color(owner.ID) {
		t.Errorf("owner ticket %+v %+v", cl, tr)
	}

	bc := s.SignIn(t, bob.ID)
	e.call(oc, "POST", "/api/boards/"+board+"/members", map[string]string{"user": "bob", "role": "editor"}, nil)
	if _, _, cl := e.ticket(bc, board); cl.U != bob.ID || cl.R != "editor" || cl.N != "bob" {
		t.Errorf("editor ticket %+v", cl)
	}

	view := e.link(oc, board, "view", 3600)
	g := s.Client()
	e.open(g, view.URL)
	st, tr, cl := e.ticket(g, board)
	if st != 200 || cl.U != "" || cl.L != view.Link.ID || cl.R != "viewer" || cl.N != "Guest" || cl.C != tickets.GuestColor ||
		tr.User.ID != "" || tr.User.Name != "Guest" || tr.Role != "viewer" {
		t.Errorf("guest ticket %d %+v %+v", st, cl, tr)
	}
	if lim := time.Now().Add(time.Hour).Unix(); cl.SE > lim+1 || cl.SE < lim-60 {
		t.Errorf("guest se %d, want about %d (the link's expiry)", cl.SE, lim)
	}
	// The guest's board page carries the guest identity and hides the project.
	res, body := testutil.Do(t, g, s.Request(t, "GET", "/b/"+board, nil))
	if res.StatusCode != 200 || !strings.Contains(body, `&#34;name&#34;:&#34;Guest&#34;`) || strings.Contains(body, `href="/#p-`) ||
		!strings.Contains(body, "data-view-only") || strings.Contains(body, "data-share-open") {
		t.Errorf("guest page %d", res.StatusCode)
	}
	if res.Header.Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("guest page referrer policy %q", res.Header.Get("Referrer-Policy"))
	}

	// A signed-in user with no role but a view cookie is a guest too, so
	// revoking the link reaches them.
	carol := s.CreateUser(t, "carol", auth.RoleUser)
	cc := s.SignIn(t, carol.ID)
	e.open(cc, view.URL)
	if _, _, cl := e.ticket(cc, board); cl.U != "" || cl.L != view.Link.ID || cl.R != "viewer" {
		t.Errorf("signed-in guest ticket %+v", cl)
	}
	// Once they have a role of their own, the link no longer matters.
	e.setMember(oc, board, carol.ID, "editor")
	if _, _, cl := e.ticket(cc, board); cl.U != carol.ID || cl.L != "" || cl.R != "editor" {
		t.Errorf("member with a view cookie %+v", cl)
	}
	// The owner's page has the share button. An editor's has it hidden (it
	// shows if they are made an owner while the page is open, js/board.js),
	// and neither has the badge.
	_, body = testutil.Do(t, oc, s.Request(t, "GET", "/b/"+board, nil))
	if !strings.Contains(body, `data-share-open data-pb-open="#share-dialog">`) || !strings.Contains(body, `id="share-dialog"`) || strings.Contains(body, "data-view-only") {
		t.Error("owner chrome")
	}
	_, body = testutil.Do(t, bc, s.Request(t, "GET", "/b/"+board, nil))
	if !strings.Contains(body, `data-share-open data-pb-open="#share-dialog" hidden>`) || strings.Contains(body, "data-view-only") {
		t.Error("editor chrome")
	}
}

// One cookie carries several boards, and a grant never opens another board.
func TestViewCookieScope(t *testing.T) {
	e := newEnv(t)
	s := e.s
	oc := s.SignIn(t, s.CreateUser(t, "ann", auth.RoleUser).ID)
	p := e.project(oc, "P")
	a, b, c := e.board(oc, p, "A"), e.board(oc, p, "B"), e.board(oc, p, "C")
	g := s.Client()
	la := e.link(oc, a, "view", 0)
	lb := e.link(oc, b, "view", 0)
	e.open(g, la.URL)
	e.open(g, lb.URL)
	for _, id := range []string{a, b} {
		if st, _, cl := e.ticket(g, id); st != 200 || cl.B != id {
			t.Errorf("board %s: %d %+v", id, st, cl)
		}
	}
	if st, _, _ := e.ticket(g, c); st != 401 {
		t.Errorf("board without a grant: %d", st)
	}
	// The cookie is path-scoped: never sent outside board routes.

	for path, want := range map[string]bool{"/b/" + a: true, "/api/boards/" + a + "/ticket": true, "/m/x": true, "/u/x": true, "/": false, "/api/projects": false, "/admin/users": false} {
		pu, _ := url.Parse(s.URL + path)
		has := slices.ContainsFunc(g.Jar.Cookies(pu), func(c *http.Cookie) bool { return c.Name == access.ViewCookieName })
		if has != want {
			t.Errorf("cookie sent to %s: %v", path, has)
		}
	}
	// A grant that names another board, even sealed with the right key,
	// resolves to nothing: the link row decides.
	role, err := s.App.Access.Resolve(context.Background(), nil, &access.ViewLink{LinkID: la.Link.ID, BoardID: c}, c)
	if err != nil || role != access.None {
		t.Errorf("link for A on C: %q %v", role, err)
	}
	// An edit link's id is not a view grant.
	el := e.link(oc, a, "edit", 0)
	if role, _ := s.App.Access.Resolve(context.Background(), nil, &access.ViewLink{LinkID: el.Link.ID, BoardID: a}, a); role != access.None {
		t.Errorf("edit link as view grant: %q", role)
	}
	// Bad tokens all get the same 404.
	for _, tok := range []string{"short", strings.Repeat("A", 43), la.URL[strings.LastIndex(la.URL, "/")+1:] + "x"} {
		if st, _ := e.open(s.Client(), "/s/"+tok); st != 404 {
			t.Errorf("token %q: %d", tok, st)
		}
	}
}

// Edit links: sign in first, join as editor, revoke falls back to the
// explicit role, and an owner's explicit change no longer depends on it.
func TestEditLinks(t *testing.T) {
	e := newEnv(t)
	s := e.s
	oc := s.SignIn(t, s.CreateUser(t, "ann", auth.RoleUser).ID)
	board := e.board(oc, e.project(oc, "P"), "B")
	bob := s.CreateUser(t, "bob", auth.RoleUser)
	vic := s.CreateUser(t, "vic", auth.RoleUser)
	dee := s.CreateUser(t, "dee", auth.RoleUser)
	l := e.link(oc, board, "edit", 0)

	if st, loc := e.open(s.Client(), l.URL); st != 303 || !strings.HasPrefix(loc, "/login?next=%2Fs%2F") {
		t.Errorf("anonymous edit link: %d %q", st, loc)
	}
	role := func(uid string) access.Role {
		r, err := s.App.Access.UserRole(context.Background(), uid, board)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	// bob joins through the link.
	e.join(s.SignIn(t, bob.ID), l.URL)
	// vic was an explicit viewer, and is raised.
	e.setMember(oc, board, vic.ID, "viewer")
	e.join(s.SignIn(t, vic.ID), l.URL)
	// dee joins, then the owner sets her to viewer explicitly.
	e.join(s.SignIn(t, dee.ID), l.URL)
	e.setMember(oc, board, dee.ID, "viewer")
	if role(bob.ID) != access.Editor || role(vic.ID) != access.Editor || role(dee.ID) != access.Viewer {
		t.Fatalf("before revoke: bob %q vic %q dee %q", role(bob.ID), role(vic.ID), role(dee.ID))
	}
	var ls struct {
		Links []struct {
			ID      string
			Members int
		}
	}
	e.call(oc, "GET", "/api/boards/"+board+"/links", nil, &ls)
	if len(ls.Links) != 1 || ls.Links[0].Members != 2 {
		t.Errorf("links %+v", ls)
	}
	e.sync.take()
	if st := e.call(oc, "DELETE", "/api/boards/"+board+"/links/"+l.Link.ID, nil, nil); st != 204 {
		t.Fatal(st)
	}
	if role(bob.ID) != access.None || role(vic.ID) != access.Viewer || role(dee.ID) != access.Viewer {
		t.Errorf("after revoke: bob %q vic %q dee %q", role(bob.ID), role(vic.ID), role(dee.ID))
	}
	kicks := e.sync.take()
	wantKicks := []kickCall{
		{board, syncclient.Kick{LinkID: l.Link.ID}},
		{board, syncclient.Kick{UserID: bob.ID}},
		{board, syncclient.Kick{UserID: vic.ID, NewRole: "viewer"}},
	}
	for _, w := range wantKicks {
		if !slices.Contains(kicks, w) {
			t.Errorf("missing kick %+v in %+v", w, kicks)
		}
	}
	if len(kicks) != len(wantKicks) {
		t.Errorf("kicks %+v", kicks)
	}
	if st, _ := e.open(s.SignIn(t, bob.ID), l.URL); st != 404 {
		t.Errorf("revoked edit link: %d", st)
	}
}

// Every access change tells the sidecar; a down sidecar breaks nothing.
func TestKicks(t *testing.T) {
	e := newEnv(t)
	s := e.s
	admin := s.CreateUser(t, "root", auth.RoleAdmin)
	owner := s.CreateUser(t, "ann", auth.RoleUser)
	bob := s.CreateUser(t, "bob", auth.RoleUser)
	oc := s.SignIn(t, owner.ID)
	proj := e.project(oc, "P")
	b1, b2 := e.board(oc, proj, "One"), e.board(oc, proj, "Two")
	e.sync.take()

	check := func(what string, want ...kickCall) {
		t.Helper()
		got := e.sync.take()
		if len(got) != len(want) {
			t.Errorf("%s: kicks %+v, want %+v", what, got, want)
			return
		}
		for _, w := range want {
			if !slices.Contains(got, w) {
				t.Errorf("%s: kicks %+v, want %+v", what, got, want)
			}
		}
	}
	e.call(oc, "POST", "/api/boards/"+b1+"/members", map[string]string{"user": "bob", "role": "editor"}, nil)
	check("add", kickCall{b1, syncclient.Kick{UserID: bob.ID, NewRole: "editor"}})
	e.setMember(oc, b1, bob.ID, "viewer")
	check("demote", kickCall{b1, syncclient.Kick{UserID: bob.ID, NewRole: "viewer"}})
	e.setMember(oc, b1, bob.ID, "viewer")
	check("no change")
	e.call(oc, "DELETE", "/api/boards/"+b1+"/members/"+bob.ID, nil, nil)
	check("remove", kickCall{b1, syncclient.Kick{UserID: bob.ID}})

	e.call(oc, "POST", "/api/projects/"+proj+"/members", map[string]string{"user": "bob", "role": "viewer"}, nil)
	check("project add", kickCall{b1, syncclient.Kick{UserID: bob.ID, NewRole: "viewer"}}, kickCall{b2, syncclient.Kick{UserID: bob.ID, NewRole: "viewer"}})
	e.setMember(oc, b2, bob.ID, "owner")
	check("board owner", kickCall{b2, syncclient.Kick{UserID: bob.ID, NewRole: "owner"}})
	e.call(oc, "DELETE", "/api/projects/"+proj+"/members/"+bob.ID, nil, nil)
	check("project remove", kickCall{b1, syncclient.Kick{UserID: bob.ID}}) // still owns b2 through its row

	ac := s.SignIn(t, admin.ID)
	e.call(ac, "PATCH", "/api/admin/users/"+bob.ID, map[string]string{"role": "admin"}, nil)
	check("promote", kickCall{b1, syncclient.Kick{UserID: bob.ID, NewRole: "owner"}})
	e.call(ac, "PATCH", "/api/admin/users/"+bob.ID, map[string]string{"role": "user"}, nil)
	check("demote admin", kickCall{b1, syncclient.Kick{UserID: bob.ID}})
	bc := s.SignIn(t, bob.ID)
	e.call(ac, "PATCH", "/api/admin/users/"+bob.ID, map[string]string{"status": "disabled"}, nil)
	check("disable", kickCall{b1, syncclient.Kick{UserID: bob.ID}}, kickCall{b2, syncclient.Kick{UserID: bob.ID}})
	if st, _, _ := e.ticket(bc, b2); st != 401 {
		t.Errorf("disabled user's session still works: %d", st)
	}

	e.call(oc, "DELETE", "/api/boards/"+b1, nil, nil)
	check("delete board", kickCall{b1, syncclient.Kick{All: true}})
	e.call(oc, "POST", "/api/projects/"+proj+"/archive", nil, nil)
	check("archive", kickCall{b2, syncclient.Kick{All: true}})

	// The sidecar is down: changes still succeed.
	e.sync.srv.Close()
	p2 := e.project(oc, "Q")
	b3 := e.board(oc, p2, "Three")
	carol := s.CreateUser(t, "carol", auth.RoleUser)
	if st := e.call(oc, "POST", "/api/boards/"+b3+"/members", map[string]string{"user": "carol", "role": "editor"}, nil); st != 201 {
		t.Errorf("add with sidecar down: %d", st)
	}
	if st := e.setMember(oc, b3, carol.ID, "viewer"); st != 200 {
		t.Errorf("set with sidecar down: %d", st)
	}
	if st := e.call(oc, "DELETE", "/api/boards/"+b3, nil, nil); st != 204 {
		t.Errorf("delete with sidecar down: %d", st)
	}
}

// Member management rules: the project owner can't be changed on a board,
// unknown users are refused, and member lists carry where a role is from.
func TestMemberRules(t *testing.T) {
	e := newEnv(t)
	s := e.s
	owner := s.CreateUser(t, "ann", auth.RoleUser)
	bob := s.CreateUser(t, "bob", auth.RoleUser)
	oc := s.SignIn(t, owner.ID)
	proj := e.project(oc, "P")
	board := e.board(oc, proj, "B")
	if st := e.setMember(oc, board, owner.ID, "viewer"); st != 409 {
		t.Errorf("demote the project owner: %d", st)
	}
	if st := e.call(oc, "POST", "/api/boards/"+board+"/members", map[string]string{"user": "nobody", "role": "editor"}, nil); st != 404 {
		t.Errorf("unknown user: %d", st)
	}
	if st := e.call(oc, "POST", "/api/boards/"+board+"/members", map[string]string{"user": "bob", "role": "admin"}, nil); st != 422 {
		t.Errorf("bad role: %d", st)
	}
	if st := e.call(oc, "POST", "/api/projects/"+proj+"/members", map[string]string{"user": "bob", "role": "editor"}, nil); st != 201 {
		t.Errorf("project member: %d", st)
	}
	var ms struct {
		Members []struct {
			Username, Role, BoardRole, ProjectRole string
			Owner, ViaLink                         bool
		}
	}
	e.call(oc, "GET", "/api/boards/"+board+"/members", nil, &ms)
	if len(ms.Members) != 2 || !ms.Members[0].Owner || ms.Members[1].Username != "bob" || ms.Members[1].Role != "editor" ||
		ms.Members[1].ProjectRole != "editor" || ms.Members[1].BoardRole != "" {
		t.Errorf("members %+v", ms)
	}
	var dir struct{ Users []map[string]string }
	e.call(oc, "GET", "/api/users?q=b", nil, &dir)
	if len(dir.Users) != 1 || dir.Users[0]["username"] != "bob" || dir.Users[0]["email"] != "" {
		t.Errorf("directory %+v", dir)
	}
	// bob sees the project on his home page and can add boards to it.
	_, body := testutil.Do(t, s.SignIn(t, bob.ID), s.Request(t, "GET", "/", nil))
	if !strings.Contains(body, `data-project-id="`+proj+`"`) || !strings.Contains(body, `data-form="new-board"`) || strings.Contains(body, "data-project-archive") {
		t.Error("bob's home page")
	}
}

func mustURL(s string) *url.URL {
	u, err := url.Parse(s)
	if err != nil {
		panic(err)
	}
	return u
}

// /s/ lookups are rate-limited per client address; only misses count.
func TestRedeemRateLimit(t *testing.T) {
	e := newEnv(t)
	s := e.s
	oc := s.SignIn(t, s.CreateUser(t, "ann", auth.RoleUser).ID)
	board := e.board(oc, e.project(oc, "P"), "B")
	l := e.link(oc, board, "view", 0)
	for i := range 40 {
		if st, _ := e.open(s.Client(), l.URL); st != 303 {
			t.Fatalf("live link open %d: %d", i, st)
		}
	}
	res, _ := testutil.Do(t, s.Client(), s.Request(t, "GET", "/s/"+strings.Repeat("A", 43), nil))
	if res.Header.Get("Cache-Control") != "no-store" || res.Header.Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("headers %v", res.Header)
	}
	for range 29 {
		e.open(s.Client(), "/s/"+strings.Repeat("B", 43))
	}
	res, _ = testutil.Do(t, s.Client(), s.Request(t, "GET", "/s/"+strings.Repeat("C", 43), nil))
	if res.StatusCode != http.StatusTooManyRequests || res.Header.Get("Retry-After") == "" {
		t.Errorf("after 30 misses: %d %q", res.StatusCode, res.Header.Get("Retry-After"))
	}
}
