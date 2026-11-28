package boards_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/boards"
	"github.com/Battleroid/loom/internal/testutil"
)

// TestSecP1TicketRateLimit: every ticket opens a socket whose first
// SyncStep1 can cost a full encode of the doc, so minting is rate-limited
// per principal (sec-findings P1). One user running out leaves others alone.
func TestSecP1TicketRateLimit(t *testing.T) {
	s := testutil.NewServer(t, testutil.Env("SYNC_INTERNAL_URL", "http://127.0.0.1:1"))
	ctx := context.Background()
	ann := s.CreateUser(t, "ann", auth.RoleUser)
	bs := boards.NewStore(s.App.DB)
	p, _ := bs.CreateProject(ctx, ann.ID, "P", accounts.AuditEntry{})
	b, _ := bs.CreateBoard(ctx, p.ID, ann.ID, "B", accounts.AuditEntry{})
	ac, ac2 := s.SignIn(t, ann.ID), s.SignIn(t, ann.ID)
	ticket := func(c *http.Client) (*http.Response, string) {
		return testutil.Do(t, c, s.Request(t, "POST", "/api/boards/"+b.ID+"/ticket", nil))
	}
	ok := 0
	var last *http.Response
	var body string
	for i := 0; i < 200; i++ {
		last, body = ticket(ac)
		if last.StatusCode != http.StatusOK {
			break
		}
		ok++
	}
	if ok < 30 || ok > 100 {
		t.Fatalf("%d tickets before the limit", ok)
	}
	if last.StatusCode != http.StatusTooManyRequests || last.Header.Get("Retry-After") == "" || !strings.Contains(body, `"error"`) {
		t.Fatalf("over the limit: %d %q %s", last.StatusCode, last.Header.Get("Retry-After"), body)
	}
	// The limit is per user, not per session.
	if res, _ := ticket(ac2); res.StatusCode != http.StatusTooManyRequests {
		t.Errorf("another session of the same user: %d", res.StatusCode)
	}
	bob := s.CreateUser(t, "bob", auth.RoleUser)
	bp, _ := bs.CreateProject(ctx, bob.ID, "Q", accounts.AuditEntry{})
	bb, _ := bs.CreateBoard(ctx, bp.ID, bob.ID, "C", accounts.AuditEntry{})
	if res, _ := testutil.Do(t, s.SignIn(t, bob.ID), s.Request(t, "POST", "/api/boards/"+bb.ID+"/ticket", nil)); res.StatusCode != http.StatusOK {
		t.Errorf("another user is limited separately: %d", res.StatusCode)
	}
}
