package share_test

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/Battleroid/loom/internal/access"
	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/testutil"
	"github.com/Battleroid/loom/internal/web"
)

// The invite loop from the bug report: someone with a view link is sent an edit
// link. Edit links need an account, loom has no sign-up, and the link used
// to send them straight to a bare sign-in form, every time they tried it.
// These tests pin the redirect logic around that sequence.

// page fetches path with c and returns the status, Location and body.
func (e *env) page(c *http.Client, method, path string, body url.Values) (int, string, string) {
	e.t.Helper()
	var req *http.Request
	if body != nil {
		req = e.s.Request(e.t, method, path, strings.NewReader(body.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		req = e.s.Request(e.t, method, path, nil)
	}
	res, text := testutil.Do(e.t, c, req)
	return res.StatusCode, res.Header.Get("Location"), text
}

func linkPath(l linkOut) string { u, _ := url.Parse(l.URL); return u.Path }

// hasViewCookie reports whether c would send loom_view to path.
func (e *env) hasViewCookie(c *http.Client, path string) bool {
	u, _ := url.Parse(e.s.URL + path)
	return slices.ContainsFunc(c.Jar.Cookies(u), func(k *http.Cookie) bool { return k.Name == access.ViewCookieName })
}

var hrefRE = regexp.MustCompile(`href="([^"]*)" data-join-(signin|view)`)

// signInPageLinks reads the sign-in page's Sign in and Continue viewing hrefs.
func signInPageLinks(t *testing.T, body string) (signIn, view string) {
	t.Helper()
	for _, m := range hrefRE.FindAllStringSubmatch(body, -1) {
		if m[2] == "signin" {
			signIn = m[1]
		} else {
			view = m[1]
		}
	}
	return
}

func passwordUser(t *testing.T, s *testutil.Server, name, pw string) *accounts.User {
	t.Helper()
	h, err := auth.HashPassword(context.Background(), pw)
	if err != nil {
		t.Fatal(err)
	}
	u, err := s.App.Accounts.Store().CreateUser(context.Background(), accounts.NewUser{Username: name, Role: auth.RoleUser, PasswordHash: h}, accounts.AuditEntry{})
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// An edit link opened without a session says what it needs instead of
// redirecting: who to ask for an account, a Sign in that comes back to the
// link, and, with a working view grant for the board, the way back to it.
// The view access itself is untouched.
func TestEditLinkWithoutSession(t *testing.T) {
	e := newEnv(t)
	s := e.s
	ann := s.CreateUser(t, "ann", auth.RoleUser)
	e.sql(`UPDATE users SET display_name = 'Ann Owner' WHERE id = ?`, ann.ID)
	oc := s.SignIn(t, ann.ID)
	board := e.board(oc, e.project(oc, "Spring shoot"), "Moodboard")
	edit := e.link(oc, board, "edit", 0)
	view := e.link(oc, board, "view", 0)
	token := strings.TrimPrefix(linkPath(edit), "/s/")

	check := func(name string, c *http.Client, wantView bool) {
		t.Helper()
		st, loc, body := e.page(c, "GET", linkPath(edit), nil)
		if st != 200 || loc != "" {
			t.Fatalf("%s: %d %q, want the sign-in page", name, st, loc)
		}
		for _, want := range []string{"data-edit-signin", "Moodboard", "Spring shoot", "Ann Owner", "data-join-noaccount", "for an invite"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: page lacks %q", name, want)
			}
		}
		if strings.Contains(body, `data-form="join"`) {
			t.Errorf("%s: an anonymous visitor got the Join form", name)
		}
		signIn, back := signInPageLinks(t, body)
		u, err := url.Parse(strings.ReplaceAll(signIn, "&amp;", "&"))
		if err != nil || u.Path != "/login" || u.Query().Get("next") != "/s/"+token {
			t.Errorf("%s: Sign in goes to %q", name, signIn)
		}
		if wantView != (back == "/b/"+board) || (!wantView && back != "") {
			t.Errorf("%s: Continue viewing %q (want it: %v)", name, back, wantView)
		}
	}

	// No cookie at all: the page, without Continue viewing.
	check("stranger", s.Client(), false)
	// A Join without a session is still refused.
	if st, _, _ := e.page(s.Client(), "POST", linkPath(edit), nil); st != 401 {
		t.Errorf("anonymous POST: %d", st)
	}

	// The guest of the report: a view grant first, then the edit link,
	// several times. Each time the page, and the board keeps working.
	g := s.Client()
	if st, loc := e.open(g, view.URL); st != 303 || loc != "/b/"+board {
		t.Fatalf("view link: %d %q", st, loc)
	}
	for i := range 3 {
		check("guest", g, true)
		if st, _, _ := e.page(g, "GET", "/b/"+board, nil); st != 200 {
			t.Fatalf("try %d: board page %d", i, st)
		}
		if st, _, cl := e.ticket(g, board); st != 200 || cl.L != view.Link.ID || cl.R != "viewer" {
			t.Fatalf("try %d: guest ticket %d %+v", i, st, cl)
		}
	}
	if !e.hasViewCookie(g, "/b/"+board) {
		t.Error("the edit link page dropped the view grant")
	}

	// A dead view grant offers no way back.
	if st := e.call(oc, "DELETE", "/api/boards/"+board+"/links/"+view.Link.ID, nil, nil); st != 204 {
		t.Fatal(st)
	}
	check("guest whose view link was revoked", g, false)
}

// The whole round trip through the real sign-in form: view link, edit
// link, Sign in, back to the link's Join page, Join, the board as an
// editor. The stale view grant goes, and opening either link again goes
// straight to the board.
func TestEditLinkSignInRoundTrip(t *testing.T) {
	e := newEnv(t)
	s := e.s
	oc := s.SignIn(t, s.CreateUser(t, "ann", auth.RoleUser).ID)
	board := e.board(oc, e.project(oc, "P"), "B")
	edit := e.link(oc, board, "edit", 0)
	view := e.link(oc, board, "view", 0)
	const pw = "correct horse battery"
	bob := passwordUser(t, s, "bob", pw)
	token := strings.TrimPrefix(linkPath(edit), "/s/")
	if got := web.SafeNext("/s/" + token); got != "/s/"+token {
		t.Fatalf("SafeNext mangles the link: %q", got)
	}

	c := s.Client()
	e.open(c, view.URL)
	_, _, body := e.page(c, "GET", linkPath(edit), nil)
	signIn, _ := signInPageLinks(t, body)
	st, _, body := e.page(c, "GET", strings.ReplaceAll(signIn, "&amp;", "&"), nil)
	if st != 200 || !strings.Contains(body, `name="next" value="/s/`+token+`"`) {
		t.Fatalf("login form: %d, next not carried", st)
	}
	st, loc, _ := e.page(c, "POST", "/login", url.Values{"username": {"bob"}, "password": {pw}, "next": {"/s/" + token}})
	if st != 303 || loc != "/s/"+token {
		t.Fatalf("sign in: %d %q, want back to the link", st, loc)
	}
	// Signed in now, still holding the view grant: the Join page, not the
	// sign-in page again.
	st, loc, body = e.page(c, "GET", loc, nil)
	if st != 200 || !strings.Contains(body, `data-form="join"`) || strings.Contains(body, "data-edit-signin") {
		t.Fatalf("after sign-in: %d %q", st, loc)
	}
	if st, loc, _ := e.page(c, "POST", linkPath(edit), nil); st != 303 || loc != "/b/"+board {
		t.Fatalf("join: %d %q", st, loc)
	}
	if e.hasViewCookie(c, "/b/"+board) {
		t.Error("the stale view grant survived the join")
	}
	if st, _, cl := e.ticket(c, board); st != 200 || cl.U != bob.ID || cl.R != "editor" || cl.L != "" {
		t.Fatalf("ticket after join: %d %+v", st, cl)
	}
	// Again: straight to the board, and the view link adds no grant back.
	if st, loc := e.open(c, edit.URL); st != 303 || loc != "/b/"+board {
		t.Errorf("edit link as a member: %d %q", st, loc)
	}
	if st, loc := e.open(c, view.URL); st != 303 || loc != "/b/"+board {
		t.Errorf("view link as a member: %d %q", st, loc)
	}
	if e.hasViewCookie(c, "/b/"+board) {
		t.Error("the view link gave a member a guest grant")
	}
	if st, _, cl := e.ticket(c, board); st != 200 || cl.R != "editor" || cl.L != "" {
		t.Errorf("ticket: %d %+v", st, cl)
	}
}

// Signed in first, then the view link (a guest on the board: no role of
// their own), then the edit link: the Join page, then an editor. A grant
// for another board is kept.
func TestEditLinkSignedInWithViewGrant(t *testing.T) {
	e := newEnv(t)
	s := e.s
	oc := s.SignIn(t, s.CreateUser(t, "ann", auth.RoleUser).ID)
	proj := e.project(oc, "P")
	board := e.board(oc, proj, "B")
	other := e.board(oc, proj, "C")
	edit := e.link(oc, board, "edit", 0)
	view := e.link(oc, board, "view", 0)
	otherView := e.link(oc, other, "view", 0)
	vic := s.CreateUser(t, "vic", auth.RoleUser)
	c := s.SignIn(t, vic.ID)
	e.open(c, otherView.URL)
	e.open(c, view.URL)
	if st, _, cl := e.ticket(c, board); st != 200 || cl.L != view.Link.ID || cl.U != "" {
		t.Fatalf("guest ticket while signed in: %d %+v", st, cl)
	}
	st, _, body := e.page(c, "GET", linkPath(edit), nil)
	if st != 200 || !strings.Contains(body, `data-form="join"`) {
		t.Fatalf("edit link: %d, want the Join page", st)
	}
	if st, loc, _ := e.page(c, "POST", linkPath(edit), nil); st != 303 || loc != "/b/"+board {
		t.Fatalf("join: %d %q", st, loc)
	}
	if st, _, cl := e.ticket(c, board); st != 200 || cl.U != vic.ID || cl.R != "editor" || cl.L != "" {
		t.Errorf("ticket after join: %d %+v", st, cl)
	}
	if st, _, cl := e.ticket(c, other); st != 200 || cl.L != otherView.Link.ID {
		t.Errorf("the other board's grant: %d %+v", st, cl)
	}
	// An explicit editor opening the view link gets no guest grant, and
	// the edit link goes straight to the board.
	eve := s.CreateUser(t, "eve", auth.RoleUser)
	e.setMember(oc, board, eve.ID, "editor")
	ec := s.SignIn(t, eve.ID)
	e.open(ec, view.URL)
	if e.grantFor(ec, board) {
		t.Error("an editor got a guest grant from the view link")
	}
	if st, loc := e.open(ec, edit.URL); st != 303 || loc != "/b/"+board {
		t.Errorf("editor opening the edit link: %d %q", st, loc)
	}
}


// grantFor reports whether c's view cookie holds a grant for board.
func (e *env) grantFor(c *http.Client, board string) bool {
	req, _ := http.NewRequest("GET", e.s.URL+"/b/"+board, nil)
	for _, k := range c.Jar.Cookies(mustURL(e.s.URL + "/b/" + board)) {
		req.AddCookie(k)
	}
	return e.s.App.Access.ViewLinkFor(req, board) != nil
}
