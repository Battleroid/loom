package share_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Battleroid/loom/internal/access"
	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/share"
	"github.com/Battleroid/loom/internal/syncclient"
	"github.com/Battleroid/loom/internal/testutil"
)

// P5: a redemption that read the link before a revoke committed can't
// leave an editor row behind: RedeemEdit checks the link again inside its
// own transaction. And a row that names a revoked link grants only what it
// had before (its prior_role, or nothing), as an expired one does.
func TestSecP5RedeemRacesRevoke(t *testing.T) {
	e := newEnv(t)
	s := e.s
	ctx := context.Background()
	oc := s.SignIn(t, s.CreateUser(t, "ann", auth.RoleUser).ID)
	board := e.board(oc, e.project(oc, "P"), "B")
	bob := s.CreateUser(t, "bob", auth.RoleUser)
	vic := s.CreateUser(t, "vic", auth.RoleUser)
	l := e.link(oc, board, "edit", 0)
	u, _ := url.Parse(l.URL)
	stale, err := s.App.Share.Store().LinkByToken(ctx, strings.TrimPrefix(u.Path, "/s/"))
	if err != nil {
		t.Fatal(err)
	}
	if st := e.call(oc, "DELETE", "/api/boards/"+board+"/links/"+l.Link.ID, nil, nil); st != 204 {
		t.Fatalf("revoke: %d", st)
	}
	err = s.App.Share.Store().RedeemEdit(ctx, stale, bob.ID, accounts.AuditEntry{})
	if !errors.Is(err, share.ErrNoLink) {
		t.Errorf("redeem with a link read before the revoke: %v", err)
	}
	if r := e.role(bob.ID, board); r != access.None {
		t.Errorf("bob's role after the racing redeem: %q", r)
	}

	// Rows that slipped in anyway (or predate this check) count as revoked.
	now := time.Now().UnixMilli()
	e.sql(`DELETE FROM board_members WHERE user_id = ?`, bob.ID)
	e.sql(`INSERT INTO board_members (board_id, user_id, role, via_link_id, created_at, updated_at) VALUES (?, ?, 'editor', ?, ?, ?)`, board, bob.ID, l.Link.ID, now, now)
	e.sql(`INSERT INTO board_members (board_id, user_id, role, via_link_id, prior_role, created_at, updated_at) VALUES (?, ?, 'editor', ?, 'viewer', ?, ?)`, board, vic.ID, l.Link.ID, now, now)
	if r := e.role(bob.ID, board); r != access.None {
		t.Errorf("a row from a revoked link grants %q", r)
	}
	if r := e.role(vic.ID, board); r != access.Viewer {
		t.Errorf("a row from a revoked link with a prior role grants %q, want viewer", r)
	}
	var ms struct {
		Members []struct {
			Username, Role string
			ViaLink        bool
		}
	}
	e.call(oc, "GET", "/api/boards/"+board+"/members", nil, &ms)
	for _, m := range ms.Members {
		if m.Username == "bob" || (m.Username == "vic" && (m.Role != "viewer" || m.ViaLink)) {
			t.Errorf("member list shows a revoked link's row: %+v", m)
		}
	}
	// The home page doesn't list the board for bob either.
	_, body := testutil.Do(t, s.SignIn(t, bob.ID), s.Request(t, "GET", "/", nil))
	if strings.Contains(body, board) {
		t.Error("bob's home page lists the board")
	}
	// A fresh edit link still works for bob: the leftover row is not
	// mistaken for an editor role, and the sweep rewrites the rest.
	bc := s.SignIn(t, bob.ID)
	if st, _ := e.join(bc, e.link(oc, board, "edit", 0).URL); st != http.StatusSeeOther {
		t.Fatalf("join a new link: %d", st)
	}
	if r := e.role(bob.ID, board); r != access.Editor {
		t.Errorf("bob after joining a new link: %q", r)
	}
	s.App.Share.SweepExpired(ctx)
	var left int
	if err := s.App.DB.R.QueryRow(`SELECT count(*) FROM board_members WHERE via_link_id = ?`, l.Link.ID).Scan(&left); err != nil || left != 0 {
		t.Errorf("%d rows still name the revoked link (%v)", left, err)
	}
}

// A2 / P6: member lookups (by name or email, and a PUT for someone not
// already listed) are limited per user, so mapping addresses or user ids to
// people is slow. Misses stay 404: the 201's member list would show a hit
// anyway, so a uniform answer would hide nothing.
func TestSecA2MemberLookupLimit(t *testing.T) {
	e := newEnv(t)
	s := e.s
	mal := s.CreateUser(t, "mallory", auth.RoleUser)
	mc := s.SignIn(t, mal.ID)
	pid := e.project(mc, "P")
	board := e.board(mc, pid, "B")
	if _, err := s.App.Accounts.Store().CreateUser(context.Background(), accounts.NewUser{Username: "secretann", Email: "ann@private.example", EmailVerified: true}, accounts.AuditEntry{}); err != nil {
		t.Fatal(err)
	}
	target := s.CreateUser(t, "target", auth.RoleUser)
	other := s.CreateUser(t, "other", auth.RoleUser)
	add := func(who string) int {
		return e.call(mc, "POST", "/api/projects/"+pid+"/members", map[string]string{"user": who, "role": "viewer"}, nil)
	}
	if st := add("ann@private.example"); st != 201 {
		t.Fatalf("add by exact email: %d", st)
	}
	if st := add("ann@private"); st != 404 {
		t.Errorf("add by a partial address: %d", st)
	}
	for i := range share.MemberLookups - 3 {
		if st := add(fmt.Sprintf("nobody%d@private.example", i)); st != 404 {
			t.Fatalf("miss %d: %d", i, st)
		}
	}
	// The last token goes on a PUT of someone not yet a member.
	if st := e.setMember(mc, board, target.ID, "viewer"); st != 200 {
		t.Fatalf("put a new member: %d", st)
	}
	if st := add("ann@private.example"); st != http.StatusTooManyRequests {
		t.Errorf("lookup past the limit: %d", st)
	}
	if st := e.setMember(mc, board, other.ID, "viewer"); st != http.StatusTooManyRequests {
		t.Errorf("put of a non-member past the limit: %d", st)
	}
	// Changing someone already listed needs no lookup.
	if st := e.setMember(mc, board, target.ID, "editor"); st != 200 {
		t.Errorf("role change of a member past the limit: %d", st)
	}
	// Another user has their own budget.
	oc := s.SignIn(t, s.CreateUser(t, "olga", auth.RoleUser).ID)
	if st := e.call(oc, "POST", "/api/projects/"+e.project(oc, "Q")+"/members", map[string]string{"user": "nobody@x.example", "role": "viewer"}, nil); st != 404 {
		t.Errorf("another user's lookup: %d", st)
	}
}

// P3: the member picker's directory carries usernames and display names,
// never user ids (anyone can own a project, so owning one proves nothing).
// Site admins still get ids.
func TestSecP3DirectoryHasNoIDs(t *testing.T) {
	e := newEnv(t)
	s := e.s
	s.CreateUser(t, "bob", auth.RoleUser)
	var dir struct{ Users []map[string]any }
	e.call(s.SignIn(t, s.CreateUser(t, "guest", auth.RoleUser).ID), "GET", "/api/users?q=b", nil, &dir)
	if len(dir.Users) != 1 || dir.Users[0]["username"] != "bob" {
		t.Fatalf("directory %+v", dir)
	}
	if _, ok := dir.Users[0]["id"]; ok {
		t.Errorf("directory shows ids: %+v", dir.Users[0])
	}
	e.call(s.SignIn(t, s.CreateUser(t, "root", auth.RoleAdmin).ID), "GET", "/api/users?q=b", nil, &dir)
	if len(dir.Users) != 1 || dir.Users[0]["id"] == nil {
		t.Errorf("admin directory %+v", dir)
	}
}

// failingSidecar fails the first kicks (fail), then records the rest.
type failingSidecar struct {
	fail atomic.Int32
	got  chan syncclient.Kick
}

func (f *failingSidecar) Kick(_ context.Context, _ string, k syncclient.Kick) error {
	if f.fail.Add(-1) >= 0 {
		return errors.New("sidecar busy")
	}
	f.got <- k
	return nil
}

// P1 (kick reliability): a kick the sidecar drops is retried with backoff,
// judged by the access at retry time, so a revoke still takes effect.
func TestSecP1KickRetried(t *testing.T) {
	e := newEnv(t)
	s := e.s
	oc := s.SignIn(t, s.CreateUser(t, "ann", auth.RoleUser).ID)
	e.board(oc, e.project(oc, "P"), "B")
	bob := s.CreateUser(t, "bob", auth.RoleUser)
	sc := &failingSidecar{got: make(chan syncclient.Kick, 8)}
	sc.fail.Store(2)
	k := share.NewKicker(sc, s.App.Access, s.App.Share.Store(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	k.SetRecheck(0)
	k.SetBackoff([]time.Duration{5 * time.Millisecond, 5 * time.Millisecond, 5 * time.Millisecond})
	k.User(context.Background(), bob.ID)
	select {
	case got := <-sc.got:
		if got.UserID != bob.ID || got.NewRole != "" {
			t.Errorf("retried kick %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a failed kick was never retried")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := k.Wait(ctx); err != nil {
		t.Error("retries still pending")
	}
}

// A3: signing out with the real kicker tells each board the user's role
// (4012) while another session lives, and closes for good (4003) after the
// last one.
func TestSecA3LogoutKicksSidecar(t *testing.T) {
	e := newEnv(t)
	s := e.s
	ann := s.CreateUser(t, "ann", auth.RoleUser)
	a, b := s.SignIn(t, ann.ID), s.SignIn(t, ann.ID)
	board := e.board(a, e.project(a, "P"), "B")
	e.sync.take()
	logout := func(c *http.Client) {
		res, _ := testutil.Do(t, c, s.Request(t, "POST", "/logout", nil))
		if res.StatusCode != http.StatusSeeOther {
			t.Fatalf("logout: %d", res.StatusCode)
		}
	}
	logout(a)
	if got := e.sync.take(); len(got) != 1 || got[0] != (kickCall{board, syncclient.Kick{UserID: ann.ID, NewRole: "owner"}}) {
		t.Errorf("logout with another session: %+v", got)
	}
	logout(b)
	if got := e.sync.take(); len(got) != 1 || got[0] != (kickCall{board, syncclient.Kick{UserID: ann.ID}}) {
		t.Errorf("last logout: %+v", got)
	}
}
