package share_test

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Battleroid/loom/internal/access"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/boards"
	"github.com/Battleroid/loom/internal/db"
	"github.com/Battleroid/loom/internal/syncclient"
	"github.com/Battleroid/loom/internal/testutil"
)

func (e *env) role(uid, board string) access.Role {
	e.t.Helper()
	r, err := e.s.App.Access.UserRole(context.Background(), uid, board)
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

// An edit link joins only through the POST behind its page's Join button:
// a GET (a crafted link, a prefetch) shows the question and changes
// nothing. View links stay one click.
func TestEditLinkJoinNeedsConfirm(t *testing.T) {
	e := newEnv(t)
	s := e.s
	oc := s.SignIn(t, s.CreateUser(t, "ann", auth.RoleUser).ID)
	proj := e.project(oc, "Spring shoot")
	board := e.board(oc, proj, "Moodboard")
	edit := e.link(oc, board, "edit", 0)
	view := e.link(oc, board, "view", 0)
	gone := e.link(oc, board, "edit", 0)
	if st := e.call(oc, "DELETE", "/api/boards/"+board+"/links/"+gone.Link.ID, nil, nil); st != 204 {
		t.Fatal(st)
	}
	stranger := s.CreateUser(t, "sam", auth.RoleUser)
	viewer := s.CreateUser(t, "vic", auth.RoleUser)
	editor := s.CreateUser(t, "eve", auth.RoleUser)
	e.setMember(oc, board, viewer.ID, "viewer")
	e.setMember(oc, board, editor.ID, "editor")
	path := func(l string) string { u, _ := url.Parse(l); return u.Path }

	cases := []struct {
		name     string
		c        *http.Client
		method   string
		link     string
		cross    bool // a cross-site POST (CSRF)
		status   int
		location string // prefix
		page     bool   // the Join page
		user     string // whose role to check afterwards
		role     access.Role
	}{
		{"anonymous GET", s.Client(), "GET", edit.URL, false, 200, "", false, "", ""}, // the sign-in page: TestEditLinkWithoutSession
		{"anonymous POST", s.Client(), "POST", edit.URL, false, 401, "", false, "", ""},
		{"stranger GET asks", s.SignIn(t, stranger.ID), "GET", edit.URL, false, 200, "", true, stranger.ID, access.None},
		{"stranger GET again", s.SignIn(t, stranger.ID), "GET", edit.URL, false, 200, "", true, stranger.ID, access.None},
		{"cross-site POST refused", s.SignIn(t, stranger.ID), "POST", edit.URL, true, 403, "", false, stranger.ID, access.None},
		{"stranger POST joins", s.SignIn(t, stranger.ID), "POST", edit.URL, false, 303, "/b/" + board, false, stranger.ID, access.Editor},
		{"explicit viewer GET asks", s.SignIn(t, viewer.ID), "GET", edit.URL, false, 200, "", true, viewer.ID, access.Viewer},
		{"explicit viewer POST is raised", s.SignIn(t, viewer.ID), "POST", edit.URL, false, 303, "/b/" + board, false, viewer.ID, access.Editor},
		{"editor GET goes straight on", s.SignIn(t, editor.ID), "GET", edit.URL, false, 303, "/b/" + board, false, editor.ID, access.Editor},
		{"revoked link POST", s.SignIn(t, stranger.ID), "POST", gone.URL, false, 404, "", false, "", ""},
		{"view link GET is one click", s.Client(), "GET", view.URL, false, 303, "/b/" + board, false, "", ""},
	}
	for _, c := range cases {
		req := s.Request(t, c.method, path(c.link), nil)
		if c.cross {
			req.Header.Set("Origin", "https://evil.example")
			req.Header.Set("Sec-Fetch-Site", "cross-site")
		}
		res, body := testutil.Do(t, c.c, req)
		if res.StatusCode != c.status || !strings.HasPrefix(res.Header.Get("Location"), c.location) {
			t.Errorf("%s: %d %q, want %d %q", c.name, res.StatusCode, res.Header.Get("Location"), c.status, c.location)
		}
		if c.page {
			for _, want := range []string{"Moodboard", "Spring shoot", `method="post"`, `action="` + path(c.link) + `"`, "data-join", "data-join-cancel"} {
				if !strings.Contains(body, want) {
					t.Errorf("%s: page lacks %q", c.name, want)
				}
			}
			for k, want := range map[string]string{"Cache-Control": "no-store", "Referrer-Policy": "no-referrer"} {
				if res.Header.Get(k) != want {
					t.Errorf("%s: %s %q", c.name, k, res.Header.Get(k))
				}
			}
		}
		if c.user != "" {
			if got := e.role(c.user, board); got != c.role {
				t.Errorf("%s: role %q, want %q", c.name, got, c.role)
			}
		}
	}
}

// An expired edit link acts like a revoke: people who joined through it
// lose that role at once for new tickets (before any sweep), the sweep
// rewrites their rows and kicks them, and explicit roles stay.
func TestEditLinkExpiry(t *testing.T) {
	e := newEnv(t)
	s := e.s
	oc := s.SignIn(t, s.CreateUser(t, "ann", auth.RoleUser).ID)
	proj := e.project(oc, "P")
	board := e.board(oc, proj, "B")
	l := e.link(oc, board, "edit", 3600)
	users := map[string]string{}
	clients := map[string]*http.Client{}
	for _, n := range []string{"bob", "vic", "dee", "pat"} {
		users[n] = s.CreateUser(t, n, auth.RoleUser).ID
		clients[n] = s.SignIn(t, users[n])
	}
	e.setMember(oc, board, users["vic"], "viewer") // raised by the link, falls back to viewer
	e.call(oc, "POST", "/api/projects/"+proj+"/members", map[string]string{"user": "pat", "role": "viewer"}, nil)
	for _, n := range []string{"bob", "vic", "dee", "pat"} {
		if st, _ := e.join(clients[n], l.URL); st != 303 {
			t.Fatalf("%s join: %d", n, st)
		}
	}
	e.setMember(oc, board, users["dee"], "editor") // explicit now: no longer the link's

	// home lists the boards a user's home page shows them, with their roles.
	home := func(n string) map[string]access.Role {
		t.Helper()
		ps, err := boards.NewStore(s.App.DB).Projects(context.Background(), &auth.Principal{UserID: users[n]})
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]access.Role{}
		for _, p := range ps {
			out["project"] = access.Viewer
			for _, b := range p.Boards {
				out[b.ID] = b.Role
			}
		}
		return out
	}
	if h := home("bob"); h[board] != access.Editor {
		t.Errorf("bob's home while the link lives: %v", h)
	}

	// While the link lives, the tickets of those whose role rests on it end
	// when it expires; an explicit editor's do not.
	var exp int64
	if err := s.App.DB.R.QueryRow(`SELECT expires_at FROM share_links WHERE id = ?`, l.Link.ID).Scan(&exp); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"bob", "vic", "pat"} {
		if st, out, cl := e.ticket(clients[n], board); st != 200 || out.Role != "editor" || cl.SE != db.Time(exp).Unix() {
			t.Errorf("%s live ticket: %d %q se %d, want %d", n, st, out.Role, cl.SE, db.Time(exp).Unix())
		}
	}
	if _, _, cl := e.ticket(clients["dee"], board); cl.SE == db.Time(exp).Unix() {
		t.Error("dee's ticket ends with the link, but her role is explicit")
	}

	e.sql(`UPDATE share_links SET expires_at = ? WHERE id = ?`, db.Millis(time.Now().Add(-time.Second)), l.Link.ID)
	e.sync.take()

	// Before the sweep: access already reads the expiry.
	want := map[string]access.Role{"bob": access.None, "vic": access.Viewer, "dee": access.Editor, "pat": access.Viewer}
	tickets := map[string]int{"bob": 403, "vic": 200, "dee": 200, "pat": 200}
	for n, r := range want {
		if got := e.role(users[n], board); got != r {
			t.Errorf("%s before sweep: %q, want %q", n, got, r)
		}
		if st, _, _ := e.ticket(clients[n], board); st != tickets[n] {
			t.Errorf("%s ticket before sweep: %d, want %d", n, st, tickets[n])
		}
	}

	// The member list agrees before the sweep too.
	var ms struct {
		Members []struct {
			Username, Role string
			ViaLink        bool
		}
	}
	e.call(oc, "GET", "/api/boards/"+board+"/members", nil, &ms)
	listed := map[string]string{}
	for _, m := range ms.Members {
		listed[m.Username] = m.Role
		if m.ViaLink {
			t.Errorf("%s still listed as joined by link", m.Username)
		}
	}
	if _, ok := listed["bob"]; ok || listed["vic"] != "viewer" || listed["dee"] != "editor" || listed["pat"] != "viewer" {
		t.Errorf("members before sweep %v", listed)
	}

	// So do the home pages: bob's no longer lists the project, vic's lists
	// the board as a viewer's.
	if h := home("bob"); len(h) != 0 {
		t.Errorf("bob's home before sweep: %v", h)
	}
	if h := home("vic"); h[board] != access.Viewer {
		t.Errorf("vic's home before sweep: %v", h)
	}

	// The sweep rewrites the rows and kicks the people who lost a role.
	s.App.Share.SweepExpired(context.Background())
	kicks := e.sync.take()
	wantKicks := []kickCall{
		{board, syncclient.Kick{UserID: users["bob"]}},
		{board, syncclient.Kick{UserID: users["vic"], NewRole: "viewer"}},
		{board, syncclient.Kick{UserID: users["pat"], NewRole: "viewer"}},
	}
	if len(kicks) != len(wantKicks) {
		t.Errorf("kicks %+v, want %+v", kicks, wantKicks)
	}
	for _, w := range wantKicks {
		if !slices.Contains(kicks, w) {
			t.Errorf("missing kick %+v in %+v", w, kicks)
		}
	}
	var rows int
	_ = s.App.DB.R.QueryRow(`SELECT count(*) FROM board_members WHERE via_link_id IS NOT NULL`).Scan(&rows)
	if rows != 0 {
		t.Errorf("%d link rows left after the sweep", rows)
	}
	for n, r := range want {
		if got := e.role(users[n], board); got != r {
			t.Errorf("%s after sweep: %q, want %q", n, got, r)
		}
	}
	s.App.Share.SweepExpired(context.Background())
	if k := e.sync.take(); len(k) != 0 {
		t.Errorf("a second sweep kicked again: %+v", k)
	}
	if st, _ := e.open(clients["bob"], l.URL); st != 404 {
		t.Errorf("expired link still opens: %d", st)
	}

	// A new link redeemed over an unswept expired row replaces it.
	l2 := e.link(oc, board, "edit", 3600)
	sam := s.CreateUser(t, "sam", auth.RoleUser).ID
	sc := s.SignIn(t, sam)
	e.join(sc, l2.URL)
	e.sql(`UPDATE share_links SET expires_at = ? WHERE id = ?`, db.Millis(time.Now().Add(-time.Second)), l2.Link.ID)
	l3 := e.link(oc, board, "edit", 0)
	if st, _ := e.join(sc, l3.URL); st != 303 {
		t.Fatalf("join l3: %d", st)
	}
	var via string
	_ = s.App.DB.R.QueryRow(`SELECT coalesce(via_link_id, '') FROM board_members WHERE board_id = ? AND user_id = ?`, board, sam).Scan(&via)
	if via != l3.Link.ID || e.role(sam, board) != access.Editor {
		t.Errorf("redeem over an expired row: via %q role %q", via, e.role(sam, board))
	}
}

// A real role beats the view cookie, and a signed-in guest who is made a
// member gets the member role on the very next ticket: their guest socket
// (whose ticket names the link) is nudged to reconnect.
func TestGuestBecomesMember(t *testing.T) {
	e := newEnv(t)
	s := e.s
	oc := s.SignIn(t, s.CreateUser(t, "ann", auth.RoleUser).ID)
	board := e.board(oc, e.project(oc, "P"), "B")
	view := e.link(oc, board, "view", 0)
	cy := s.CreateUser(t, "cy", auth.RoleUser)
	cc := s.SignIn(t, cy.ID)
	if st, _ := e.open(cc, view.URL); st != 303 {
		t.Fatal(st)
	}
	cases := []struct {
		name     string
		change   func()
		role     string
		guest    bool
		wantKick []kickCall
	}{
		{"guest", func() {}, "viewer", true, nil},
		{"made an editor", func() {
			e.call(oc, "POST", "/api/boards/"+board+"/members", map[string]string{"user": "cy", "role": "editor"}, nil)
		}, "editor", false,
			[]kickCall{{board, syncclient.Kick{UserID: cy.ID, NewRole: "editor"}}, {board, syncclient.Kick{LinkID: view.Link.ID, NewRole: "viewer"}}}},
		{"explicit viewer beats the cookie too", func() { e.setMember(oc, board, cy.ID, "viewer") }, "viewer", false,
			[]kickCall{{board, syncclient.Kick{UserID: cy.ID, NewRole: "viewer"}}}},
		{"removed: a guest again", func() { e.call(oc, "DELETE", "/api/boards/"+board+"/members/"+cy.ID, nil, nil) }, "viewer", true,
			[]kickCall{{board, syncclient.Kick{UserID: cy.ID}}}},
	}
	for _, c := range cases {
		e.sync.take()
		c.change()
		got := e.sync.take()
		if len(got) != len(c.wantKick) {
			t.Errorf("%s: kicks %+v, want %+v", c.name, got, c.wantKick)
		}
		for _, w := range c.wantKick {
			if !slices.Contains(got, w) {
				t.Errorf("%s: missing kick %+v in %+v", c.name, w, got)
			}
		}
		st, out, cl := e.ticket(cc, board)
		if st != 200 || out.Role != c.role || (cl.L != "") != c.guest || (cl.U == cy.ID) == c.guest {
			t.Errorf("%s: ticket %d role %q u %q l %q", c.name, st, out.Role, cl.U, cl.L)
		}
	}
}

// collect polls the fake sidecar until it has seen n kicks (or 5 s pass).
func (e *env) collect(n int) []kickCall {
	deadline := time.Now().Add(5 * time.Second)
	var got []kickCall
	for len(got) < n && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
		got = append(got, e.sync.take()...)
	}
	return got
}

// Kicks are repeated after the ticket window, judged by the access then, so
// a socket opened with a ticket minted just before the change is closed too.
func TestKicksRepeatAfterTicketWindow(t *testing.T) {
	e := newEnv(t)
	s := e.s
	s.App.Share.Kicker().SetRecheck(50 * time.Millisecond)
	oc := s.SignIn(t, s.CreateUser(t, "ann", auth.RoleUser).ID)
	board := e.board(oc, e.project(oc, "P"), "B")
	bob := s.CreateUser(t, "bob", auth.RoleUser)
	e.call(oc, "POST", "/api/boards/"+board+"/members", map[string]string{"user": "bob", "role": "editor"}, nil)
	if got := e.collect(2); len(got) != 2 { // the add and its repeat
		t.Fatalf("add kicks %+v", got)
	}

	e.setMember(oc, board, bob.ID, "viewer")
	e.call(oc, "DELETE", "/api/boards/"+board+"/members/"+bob.ID, nil, nil)
	want := []kickCall{
		{board, syncclient.Kick{UserID: bob.ID, NewRole: "viewer"}}, // the demotion
		{board, syncclient.Kick{UserID: bob.ID}},                    // the removal
		{board, syncclient.Kick{UserID: bob.ID}},                    // both repeats: no role left by then
		{board, syncclient.Kick{UserID: bob.ID}},
	}
	got := e.collect(len(want))
	slices.SortFunc(got, func(a, b kickCall) int { return strings.Compare(a.NewRole, b.NewRole) })
	slices.SortFunc(want, func(a, b kickCall) int { return strings.Compare(a.NewRole, b.NewRole) })
	if !slices.Equal(got, want) {
		t.Errorf("kicks %+v, want %+v", got, want)
	}

	// A deleted board is closed again; a guest nudge is not repeated.
	e.call(oc, "DELETE", "/api/boards/"+board, nil, nil)
	if got := e.collect(2); len(got) != 2 || !got[0].All || !got[1].All {
		t.Errorf("board delete kicks %+v", got)
	}
}

// The /s/ lookup limit is per client address (behind a trusted proxy, the
// X-Forwarded-For address): one address running out leaves another alone.
func TestRedeemLimitPerAddress(t *testing.T) {
	e := newEnv(t, testutil.Env("TRUSTED_PROXIES", "127.0.0.1/32,::1/128"))
	s := e.s
	miss := func(ip string) int {
		req := s.Request(t, "GET", "/s/"+strings.Repeat("Z", 43), nil)
		req.Header.Set("X-Forwarded-For", ip)
		res, _ := testutil.Do(t, s.Client(), req)
		return res.StatusCode
	}
	for i := range 30 {
		if st := miss("203.0.113.7"); st != 404 {
			t.Fatalf("miss %d: %d", i, st)
		}
	}
	if st := miss("203.0.113.7"); st != http.StatusTooManyRequests {
		t.Errorf("31st miss from one address: %d", st)
	}
	if st := miss("198.51.100.9"); st != 404 {
		t.Errorf("another address is limited too: %d", st)
	}
	if st := miss("203.0.113.8"); st != 404 {
		t.Errorf("a neighbouring address is limited too: %d", st)
	}
}
