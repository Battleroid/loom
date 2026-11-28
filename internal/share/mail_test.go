package share_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/mail"
	"github.com/Battleroid/loom/internal/share"
	"github.com/Battleroid/loom/internal/testutil"
)

// userWithEmail makes an account that has an address.
func userWithEmail(t *testing.T, e *env, name, email string) *accounts.User {
	t.Helper()
	u, err := e.s.App.Accounts.Store().CreateUser(context.Background(), accounts.NewUser{Username: name, Email: email, EmailVerified: true, Role: auth.RoleUser}, accounts.AuditEntry{})
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func tokenOf(url string) string { return url[strings.LastIndex(url, "/s/")+3:] }

func auditCount(t *testing.T, e *env, action string) int {
	t.Helper()
	var n int
	if err := e.s.App.DB.R.QueryRowContext(context.Background(), `SELECT count(*) FROM audit_log WHERE action = ?`, action).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestEmailLink(t *testing.T) {
	fake := &mail.Fake{}
	e := newEnv(t, testutil.Mail(fake))
	owner := userWithEmail(t, e, "ann", "ann@example.com")
	oc := e.s.SignIn(t, owner.ID)
	proj := e.project(oc, "Shoot")
	board := e.board(oc, proj, "Moodboard")
	l := e.link(oc, board, "view", 3600)
	path := "/api/boards/" + board + "/links/" + l.Link.ID + "/email"

	var out struct{ Sent int }
	st := e.call(oc, "POST", path, map[string]any{
		"token": tokenOf(l.URL), "to": []string{"bo@example.com", " Cy@Example.com ", "bo@example.com"}, "note": "<b>have a look</b>",
	}, &out)
	if st != 200 || out.Sent != 2 {
		t.Fatalf("send: %d %+v", st, out)
	}
	sent := fake.Sent()
	if len(sent) != 2 {
		t.Fatalf("%d messages, want one per recipient", len(sent))
	}
	for i, want := range []string{"bo@example.com", "Cy@Example.com"} {
		m := sent[i]
		if len(m.To) != 1 || m.To[0] != want {
			t.Errorf("message %d goes to %v", i, m.To)
		}
		if !strings.Contains(m.Text, l.URL) || !strings.Contains(m.HTML, `href="`+l.URL+`"`) {
			t.Errorf("message %d lacks the link", i)
		}
		if !strings.Contains(m.Subject, "ann shared") || !strings.Contains(m.Subject, "Moodboard") {
			t.Errorf("subject %q", m.Subject)
		}
		if strings.Contains(m.HTML, "<b>have a look") || !strings.Contains(m.HTML, "&lt;b&gt;have a look") {
			t.Errorf("note not escaped in HTML:\n%s", m.HTML)
		}
		if strings.Contains(m.Text+m.HTML, "bo@example.com") && want != "bo@example.com" {
			t.Errorf("message %d shows another recipient's address", i)
		}
	}
	if n := auditCount(t, e, "link.email"); n != 1 {
		t.Errorf("audit rows = %d", n)
	}
	var det string
	_ = e.s.App.DB.R.QueryRow(`SELECT details FROM audit_log WHERE action = 'link.email'`).Scan(&det)
	if strings.Contains(det, tokenOf(l.URL)) || !strings.Contains(det, "bo@example.com") {
		t.Errorf("audit details %s", det)
	}

	// The links list says mail is on.
	var ls struct{ Mail bool }
	e.call(oc, "GET", "/api/boards/"+board+"/links", nil, &ls)
	if !ls.Mail {
		t.Error("links list does not say mail is on")
	}
}

func TestEmailLinkRefusals(t *testing.T) {
	fake := &mail.Fake{}
	e := newEnv(t, testutil.Mail(fake))
	oc := e.s.SignIn(t, userWithEmail(t, e, "ann", "ann@example.com").ID)
	proj := e.project(oc, "Shoot")
	board := e.board(oc, proj, "Moodboard")
	other := e.board(oc, proj, "Other")
	l := e.link(oc, board, "edit", 0)
	ol := e.link(oc, other, "view", 0)
	path := "/api/boards/" + board + "/links/" + l.Link.ID + "/email"
	good := map[string]any{"token": tokenOf(l.URL), "to": []string{"bo@example.com"}}
	with := func(k string, v any) map[string]any {
		m := map[string]any{}
		for a, b := range good {
			m[a] = b
		}
		m[k] = v
		return m
	}
	eleven := make([]string, 11)
	for i := range eleven {
		eleven[i] = fmt.Sprintf("p%d@example.com", i)
	}
	for name, c := range map[string]struct {
		path string
		body map[string]any
		want int
	}{
		"a token that is not the link":    {path, with("token", tokenOf(ol.URL)), 404},
		"a made-up token":                 {path, with("token", strings.Repeat("A", 43)), 404},
		"a URL in place of the token":     {path, with("token", l.URL), 404},
		"the link id of another board":    {"/api/boards/" + board + "/links/" + ol.Link.ID + "/email", with("token", tokenOf(ol.URL)), 404},
		"no recipient":                    {path, with("to", []string{}), 422},
		"a name, not an address":          {path, with("to", []string{"Bo <bo@example.com>"}), 422},
		"not an address":                  {path, with("to", []string{"nobody"}), 422},
		"eleven recipients":               {path, with("to", eleven), 422},
		"a note over the limit":           {path, with("note", strings.Repeat("x", mail.MaxNote+1)), 422},
		"an unknown field":                {path, with("html", "<p>"), 400},
		"a link of a board that is not 1": {"/api/boards/" + other + "/links/" + l.Link.ID + "/email", good, 404},
	} {
		if st := e.call(oc, "POST", c.path, c.body, nil); st != c.want {
			t.Errorf("%s: %d, want %d", name, st, c.want)
		}
	}
	// A revoked link can't be emailed.
	if st := e.call(oc, "DELETE", "/api/boards/"+board+"/links/"+l.Link.ID, nil, nil); st != 204 {
		t.Fatalf("revoke: %d", st)
	}
	if st := e.call(oc, "POST", path, good, nil); st != 404 {
		t.Errorf("revoked: %d", st)
	}
	// Only an owner may.
	ed := e.s.CreateUser(t, "eve", auth.RoleUser)
	e.call(oc, "POST", "/api/boards/"+board+"/members", map[string]string{"user": "eve", "role": "editor"}, nil)
	l2 := e.link(oc, board, "view", 0)
	if st := e.call(e.s.SignIn(t, ed.ID), "POST", "/api/boards/"+board+"/links/"+l2.Link.ID+"/email", map[string]any{"token": tokenOf(l2.URL), "to": []string{"bo@example.com"}}, nil); st != 403 {
		t.Errorf("editor: %d", st)
	}
	// Anonymous callers are turned away.
	if st := e.call(e.s.Client(), "POST", path, good, nil); st != 401 {
		t.Errorf("anonymous: %d", st)
	}
	if n := len(fake.Sent()); n != 0 {
		t.Errorf("%d messages leaked past the refusals", n)
	}
}

func TestEmailLinkRateLimit(t *testing.T) {
	fake := &mail.Fake{}
	e := newEnv(t, testutil.Mail(fake))
	oc := e.s.SignIn(t, e.s.CreateUser(t, "ann", auth.RoleUser).ID)
	proj := e.project(oc, "Shoot")
	board := e.board(oc, proj, "Moodboard")
	l := e.link(oc, board, "view", 0)
	path := "/api/boards/" + board + "/links/" + l.Link.ID + "/email"
	batch := func(n int, prefix string) map[string]any {
		var to []string
		for i := 0; i < n; i++ {
			to = append(to, fmt.Sprintf("%s%d@example.com", prefix, i))
		}
		return map[string]any{"token": tokenOf(l.URL), "to": to}
	}
	// Failures hand the allowance back: a backed-up queue costs nothing.
	fake.FailWith(mail.ErrQueueFull)
	for i := 0; i < 5; i++ {
		if st := e.call(oc, "POST", path, batch(10, "x"), nil); st != 503 {
			t.Fatalf("a full queue: %d", st)
		}
	}
	fake.FailWith(nil)
	for i := 0; i < share.MailPerHour/10; i++ {
		if st := e.call(oc, "POST", path, batch(10, fmt.Sprint("a", i, "-")), nil); st != 200 {
			t.Fatalf("batch %d: %d", i, st)
		}
	}
	if st := e.call(oc, "POST", path, batch(1, "late"), nil); st != 429 {
		t.Fatalf("past the limit: %d", st)
	}
	if n := len(fake.Sent()); n != share.MailPerHour {
		t.Errorf("%d sent, want %d", n, share.MailPerHour)
	}
	// Another user has an allowance of their own.
	bo := e.s.SignIn(t, e.s.CreateUser(t, "bo", auth.RoleUser).ID)
	bproj := e.project(bo, "Mine")
	bboard := e.board(bo, bproj, "B")
	bl := e.link(bo, bboard, "view", 0)
	if st := e.call(bo, "POST", "/api/boards/"+bboard+"/links/"+bl.Link.ID+"/email", map[string]any{"token": tokenOf(bl.URL), "to": []string{"z@example.com"}}, nil); st != 200 {
		t.Errorf("another user: %d", st)
	}
}

func TestEmailOffWithoutMail(t *testing.T) {
	e := newEnv(t) // no SMTP: mail.Disabled
	oc := e.s.SignIn(t, e.s.CreateUser(t, "ann", auth.RoleUser).ID)
	proj := e.project(oc, "Shoot")
	board := e.board(oc, proj, "Moodboard")
	l := e.link(oc, board, "view", 0)
	if st := e.call(oc, "POST", "/api/boards/"+board+"/links/"+l.Link.ID+"/email", map[string]any{"token": tokenOf(l.URL), "to": []string{"bo@example.com"}}, nil); st != 409 {
		t.Errorf("email with mail off: %d", st)
	}
	var ls, ms struct{ Mail bool }
	e.call(oc, "GET", "/api/boards/"+board+"/links", nil, &ls)
	e.call(oc, "GET", "/api/boards/"+board+"/members", nil, &ms)
	if ls.Mail || ms.Mail {
		t.Error("the API says mail is on")
	}
	// Adding with notify while mail is off just adds.
	e.s.CreateUser(t, "bo", auth.RoleUser)
	var add struct{ NotifyError string }
	if st := e.call(oc, "POST", "/api/boards/"+board+"/members", map[string]any{"user": "bo", "role": "editor", "notify": true}, &add); st != 201 || add.NotifyError != "" {
		t.Errorf("add: %d %+v", st, add)
	}
}

func TestNotifyMember(t *testing.T) {
	fake := &mail.Fake{}
	e := newEnv(t, testutil.Mail(fake))
	owner := userWithEmail(t, e, "ann", "ann@example.com")
	oc := e.s.SignIn(t, owner.ID)
	userWithEmail(t, e, "bo", "bo@example.com")
	e.s.CreateUser(t, "carol", auth.RoleUser) // no address
	userWithEmail(t, e, "dee", "dee@example.com")
	proj := e.project(oc, "Shoot")
	board := e.board(oc, proj, "Moodboard")
	add := func(user, role string, notify bool) (int, map[string]any) {
		var out map[string]any
		st := e.call(oc, "POST", "/api/boards/"+board+"/members", map[string]any{"user": user, "role": role, "notify": notify}, &out)
		return st, out
	}

	if st, out := add("bo", "editor", true); st != 201 || out["notifyError"] != nil {
		t.Fatalf("add bo: %d %v", st, out)
	}
	sent := fake.Sent()
	if len(sent) != 1 || sent[0].To[0] != "bo@example.com" {
		t.Fatalf("sent %+v", sent)
	}
	m := sent[0]
	if !strings.Contains(m.Text, e.s.URL+"/b/"+board) || !strings.Contains(m.Text, "edit the board") || !strings.Contains(m.Subject, "ann shared") {
		t.Errorf("message:\n%s\n%s", m.Subject, m.Text)
	}
	if strings.Contains(m.Text, "/s/") {
		t.Error("a member's email carries a share-link path")
	}
	if n := auditCount(t, e, "member.notify"); n != 1 {
		t.Errorf("member.notify audit rows = %d", n)
	}

	// Unchecked: no mail.
	if st, _ := add("dee", "viewer", false); st != 201 || len(fake.Sent()) != 1 {
		t.Fatalf("notify=false sent mail: %d", len(fake.Sent()))
	}
	// No address: added, nothing sent, and the answer is the same as for bo,
	// so it can't be used to learn who has an address.
	st, out := add("carol", "viewer", true)
	if st != 201 || len(fake.Sent()) != 1 {
		t.Fatalf("carol: %d, %d sent", st, len(fake.Sent()))
	}
	for k := range out {
		if k != "members" && k != "mail" {
			t.Errorf("answer for carol has %q", k)
		}
	}
	// The mail failing doesn't undo the add, and says so.
	fake.FailWith(errors.New("boom"))
	e.s.CreateUser(t, "erin", auth.RoleUser)
	userWithEmail(t, e, "fay", "fay@example.com")
	st, out = add("fay", "viewer", true)
	if st != 201 || out["notifyError"] == nil {
		t.Errorf("failed mail: %d %v", st, out)
	}
	fake.FailWith(nil)
	// The hourly allowance is shared with link emails: after 20 messages the
	// add still works and says why nobody was told.
	warned := false
	for i := 0; i < share.MailPerHour+2; i++ {
		u := fmt.Sprintf("u%d", i)
		userWithEmail(t, e, u, u+"@example.com")
		st, out := add(u, "viewer", true)
		if st != 201 {
			t.Fatalf("add %s: %d", u, st)
		}
		warned = warned || out["notifyError"] != nil
	}
	if !warned {
		t.Error("no warning once the allowance ran out")
	}
	if n := len(fake.Sent()); n != share.MailPerHour {
		t.Errorf("%d sent, want %d", n, share.MailPerHour)
	}
	// With the allowance spent, the answer is the same for a person with an
	// address and one without: it cannot be used to find out who has one.
	e.s.CreateUser(t, "noaddr", auth.RoleUser)
	userWithEmail(t, e, "hasaddr", "hasaddr@example.com")
	_, none := add("noaddr", "viewer", true)
	_, has := add("hasaddr", "viewer", true)
	if none["notifyError"] == nil || none["notifyError"] != has["notifyError"] {
		t.Errorf("answers differ once the allowance is spent: %v vs %v", none["notifyError"], has["notifyError"])
	}
}
