package boards_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/boards"
	"github.com/Battleroid/loom/internal/syncclient"
	"github.com/Battleroid/loom/internal/synckey"
	"github.com/Battleroid/loom/internal/testutil"
)

// kicks is a fake sidecar internal API that records kick calls by board.
type kicks struct {
	mu  sync.Mutex
	got map[string][]syncclient.Kick
	srv *httptest.Server
}

func newKicks(t *testing.T) *kicks {
	k := &kicks{got: map[string][]syncclient.Kick{}}
	bearer := "Bearer " + synckey.Bearer([]byte(testutil.SyncSecret))
	k.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/") // internal docs {id} kick
		if r.Header.Get("Authorization") != bearer || len(parts) != 4 || parts[3] != "kick" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var kk syncclient.Kick
		_ = json.NewDecoder(r.Body).Decode(&kk)
		k.mu.Lock()
		k.got[parts[2]] = append(k.got[parts[2]], kk)
		k.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(k.srv.Close)
	return k
}

func (k *kicks) of(board string) []syncclient.Kick {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.got[board]
}

// deleteProject sends DELETE /api/projects/{id} {"name"} as c.
func deleteProject(t *testing.T, s *testutil.Server, c *http.Client, id, name string) int {
	t.Helper()
	b, _ := json.Marshal(map[string]string{"name": name})
	req := s.Request(t, "DELETE", "/api/projects/"+id, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	res, _ := testutil.Do(t, c, req)
	return res.StatusCode
}

// A live project is deleted by its owners (the owner, a member with the
// owner role, a site admin) after naming it; an archived one only by its
// owner or a site admin. Its boards go with it: /b/ and share links answer
// 404, it leaves every list, it can't be restored, its sockets close with
// 4004, and the delete is audited.
func TestDeleteProject(t *testing.T) {
	k := newKicks(t)
	s := testutil.NewServer(t, testutil.Env("SYNC_INTERNAL_URL", k.srv.URL))
	s.App.Share.Kicker().SetRecheck(0)
	ctx := context.Background()
	ann := s.CreateUser(t, "ann", auth.RoleUser)
	carl := s.CreateUser(t, "carl", auth.RoleUser)
	bob := s.CreateUser(t, "bob", auth.RoleUser)
	dan := s.CreateUser(t, "dan", auth.RoleUser)
	root := s.CreateUser(t, "root", auth.RoleAdmin)
	bs := boards.NewStore(s.App.DB)
	live, _ := bs.CreateProject(ctx, ann.ID, "Shoot", accounts.AuditEntry{})
	b1, _ := bs.CreateBoard(ctx, live.ID, ann.ID, "One", accounts.AuditEntry{})
	b2, _ := bs.CreateBoard(ctx, live.ID, ann.ID, "Two", accounts.AuditEntry{})
	for _, m := range []struct{ uid, role string }{{carl.ID, "owner"}, {bob.ID, "editor"}} {
		if _, err := s.App.DB.W.Exec(`INSERT INTO project_members (project_id, user_id, role, created_at, updated_at) VALUES (?, ?, ?, 0, 0)`, live.ID, m.uid, m.role); err != nil {
			t.Fatal(err)
		}
	}
	_, token, err := s.App.Share.Store().CreateLink(ctx, b1.ID, "view", "", nil, accounts.AuditEntry{})
	if err != nil {
		t.Fatal(err)
	}
	ac, cc, bc, dc, rc := s.SignIn(t, ann.ID), s.SignIn(t, carl.ID), s.SignIn(t, bob.ID), s.SignIn(t, dan.ID), s.SignIn(t, root.ID)

	if st := deleteProject(t, s, bc, live.ID, "Shoot"); st != http.StatusForbidden {
		t.Errorf("an editor deletes: %d", st)
	}
	if st := deleteProject(t, s, dc, live.ID, "Shoot"); st != http.StatusForbidden {
		t.Errorf("a stranger deletes: %d", st)
	}
	if st := deleteProject(t, s, ac, live.ID, "shoot"); st != http.StatusUnprocessableEntity {
		t.Errorf("the wrong name: %d", st)
	}
	if st := deleteProject(t, s, cc, live.ID, "Shoot"); st != http.StatusNoContent {
		t.Fatalf("a member owner deletes: %d", st)
	}
	for _, b := range []string{b1.ID, b2.ID} {
		if res, _ := testutil.Do(t, ac, s.Request(t, "GET", "/b/"+b, nil)); res.StatusCode != http.StatusNotFound {
			t.Errorf("/b/%s after delete: %d", b, res.StatusCode)
		}
		got := k.of(b)
		if len(got) != 1 || !got[0].All || !got[0].Gone {
			t.Errorf("kicks on %s: %+v", b, got)
		}
	}
	guest := s.Client()
	if res, _ := testutil.Do(t, guest, s.Request(t, "GET", "/s/"+token, nil)); res.StatusCode != http.StatusNotFound {
		t.Errorf("share link after delete: %d", res.StatusCode)
	}
	for _, c := range []*http.Client{ac, rc} {
		for _, path := range []string{"/", "/?archived=1"} {
			if body := page(t, s, c, path); strings.Contains(body, live.ID) {
				t.Errorf("%s still lists the deleted project", path)
			}
		}
	}
	req := s.Request(t, "POST", "/api/projects/"+live.ID+"/restore", nil)
	req.Header.Set("Accept", "application/json")
	if res, _ := testutil.Do(t, rc, req); res.StatusCode != http.StatusNotFound {
		t.Errorf("restore a deleted project: %d", res.StatusCode)
	}
	if st := deleteProject(t, s, ac, live.ID, "Shoot"); st != http.StatusNotFound {
		t.Errorf("delete twice: %d", st)
	}
	var deleted, liveBoards, audits int
	_ = s.App.DB.R.QueryRow(`SELECT count(*) FROM projects WHERE id = ? AND deleted_at IS NOT NULL AND archived_at IS NOT NULL`, live.ID).Scan(&deleted)
	_ = s.App.DB.R.QueryRow(`SELECT count(*) FROM boards WHERE project_id = ? AND deleted_at IS NULL`, live.ID).Scan(&liveBoards)
	_ = s.App.DB.R.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'project.delete' AND target = ?`, "project:"+live.ID).Scan(&audits)
	if deleted != 1 || liveBoards != 0 || audits != 1 {
		t.Errorf("deleted %d, live boards %d, audit rows %d", deleted, liveBoards, audits)
	}

	// Archived: the member owner no longer sees it; its owner and an admin do.
	arch, _ := bs.CreateProject(ctx, ann.ID, "Old", accounts.AuditEntry{})
	ab, _ := bs.CreateBoard(ctx, arch.ID, ann.ID, "Board", accounts.AuditEntry{})
	if _, err := s.App.DB.W.Exec(`INSERT INTO project_members (project_id, user_id, role, created_at, updated_at) VALUES (?, ?, 'owner', 0, 0)`, arch.ID, carl.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := bs.ArchiveProject(ctx, arch.ID, accounts.AuditEntry{}); err != nil {
		t.Fatal(err)
	}
	if st := deleteProject(t, s, cc, arch.ID, "Old"); st != http.StatusNotFound {
		t.Errorf("a member owner deletes an archived project: %d", st)
	}
	if st := deleteProject(t, s, rc, arch.ID, "Old"); st != http.StatusNoContent {
		t.Fatalf("an admin deletes an archived project: %d", st)
	}
	var abDeleted int
	_ = s.App.DB.R.QueryRow(`SELECT count(*) FROM boards WHERE id = ? AND deleted_at IS NOT NULL`, ab.ID).Scan(&abDeleted)
	if abDeleted != 1 {
		t.Error("the archived project's board is not deleted")
	}

	// Its owner deletes their own archived project too.
	own, _ := bs.CreateProject(ctx, ann.ID, "Mine", accounts.AuditEntry{})
	if _, err := bs.ArchiveProject(ctx, own.ID, accounts.AuditEntry{}); err != nil {
		t.Fatal(err)
	}
	if st := deleteProject(t, s, ac, own.ID, "Mine"); st != http.StatusNoContent {
		t.Errorf("the owner deletes their archived project: %d", st)
	}
}
