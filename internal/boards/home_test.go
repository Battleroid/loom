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
	"github.com/Battleroid/loom/internal/version"
)

func page(t *testing.T, s *testutil.Server, c *http.Client, path string) string {
	t.Helper()
	res, body := testutil.Do(t, c, s.Request(t, "GET", path, nil))
	if res.StatusCode != 200 {
		t.Fatalf("%s: %d", path, res.StatusCode)
	}
	return body
}

// Site admins see everyone's projects with their owners; archived projects
// are listed behind a toggle and restored by their owner or an admin.
func TestAllProjectsAndRestore(t *testing.T) {
	s := testutil.NewServer(t, testutil.Env("SYNC_INTERNAL_URL", "http://127.0.0.1:1"))
	ctx := context.Background()
	root := s.CreateUser(t, "root", auth.RoleAdmin)
	ann := s.CreateUser(t, "ann", auth.RoleUser)
	bob := s.CreateUser(t, "bob", auth.RoleUser)
	bs := boards.NewStore(s.App.DB)
	annP, _ := bs.CreateProject(ctx, ann.ID, "Ann's shoot", accounts.AuditEntry{})
	annB, _ := bs.CreateBoard(ctx, annP.ID, ann.ID, "Moodboard", accounts.AuditEntry{})
	rootP, _ := bs.CreateProject(ctx, root.ID, "Root's own", accounts.AuditEntry{})
	rc, ac, bc := s.SignIn(t, root.ID), s.SignIn(t, ann.ID), s.SignIn(t, bob.ID)

	home := page(t, s, rc, "/")
	if !strings.Contains(home, "data-admin-projects") || !strings.Contains(home, `data-admin-project-id="`+annP.ID+`"`) ||
		!strings.Contains(home, "<td>Ann&#39;s shoot</td>") || !strings.Contains(home, `href="/b/`+annB.ID+`"`) || !strings.Contains(home, "<td>ann</td>") {
		t.Error("admin home lacks ann's project in All projects")
	}
	if strings.Contains(home, `data-admin-project-id="`+rootP.ID+`"`) {
		t.Error("the admin's own project is listed twice")
	}
	if strings.Contains(page(t, s, ac, "/"), "data-admin-projects") {
		t.Error("a non-admin sees All projects")
	}

	call := func(c *http.Client, method, path string) int {
		req := s.Request(t, method, path, nil)
		req.Header.Set("Accept", "application/json")
		res, _ := testutil.Do(t, c, req)
		return res.StatusCode
	}
	if st := call(ac, "POST", "/api/projects/"+annP.ID+"/archive"); st != 204 {
		t.Fatalf("archive: %d", st)
	}
	if strings.Contains(page(t, s, ac, "/"), `data-project-id="`+annP.ID+`"`) {
		t.Error("archived project still listed")
	}
	cases := []struct {
		name   string
		c      *http.Client
		listed bool // under ?archived=1
		status int  // restore
	}{
		{"stranger", bc, false, 404},
		{"owner", ac, true, 204},
		{"owner again (not archived)", ac, false, 404},
	}
	for _, c := range cases {
		arch := page(t, s, c.c, "/?archived=1")
		if !strings.Contains(arch, "data-archived ") && !strings.Contains(arch, "data-archived aria") {
			t.Errorf("%s: no archived section", c.name)
		}
		if got := strings.Contains(arch, `data-archived-project-id="`+annP.ID+`"`); got != c.listed {
			t.Errorf("%s: listed %v, want %v", c.name, got, c.listed)
		}
		if st := call(c.c, "POST", "/api/projects/"+annP.ID+"/restore"); st != c.status {
			t.Errorf("%s: restore %d, want %d", c.name, st, c.status)
		}
	}
	if !strings.Contains(page(t, s, ac, "/"), `data-project-id="`+annP.ID+`"`) {
		t.Error("restored project not back on the owner's home")
	}
	if res, _ := testutil.Do(t, ac, s.Request(t, "GET", "/b/"+annB.ID, nil)); res.StatusCode != 200 {
		t.Errorf("restored board: %d", res.StatusCode)
	}
	// An admin restores anyone's.
	call(ac, "POST", "/api/projects/"+annP.ID+"/archive")
	if !strings.Contains(page(t, s, rc, "/?archived=1"), `data-archived-project-id="`+annP.ID+`"`) {
		t.Error("admin doesn't see ann's archived project")
	}
	if st := call(rc, "POST", "/api/projects/"+annP.ID+"/restore"); st != 204 {
		t.Errorf("admin restore: %d", st)
	}
	if strings.Contains(page(t, s, rc, "/"), `data-admin-project-id="`+annP.ID+`"`) == false {
		t.Error("restored project not back in All projects")
	}
}

// The user menu shows the running version, to signed-in users only.
func TestUserMenuVersion(t *testing.T) {
	s := testutil.NewServer(t)
	ann := s.CreateUser(t, "ann", auth.RoleUser)
	home := page(t, s, s.SignIn(t, ann.ID), "/")
	if !strings.Contains(home, `data-version>loom `+version.Version+` · `+version.Short()+`</p>`) {
		t.Error("no version line in the user menu")
	}
	res, body := testutil.Do(t, s.Client(), s.Request(t, "GET", "/login", nil))
	if res.StatusCode != 200 || strings.Contains(body, "data-version") {
		t.Errorf("signed-out page shows the version: %d", res.StatusCode)
	}
}

// The header menu shows the user's avatar picture once they have one.
func TestUserMenuAvatar(t *testing.T) {
	s := testutil.NewServer(t)
	ann := s.CreateUser(t, "ann", auth.RoleUser)
	c := s.SignIn(t, ann.ID)
	if strings.Contains(page(t, s, c, "/"), "data-avatar-img") {
		t.Error("an avatar picture without an avatar")
	}
	if _, err := s.App.DB.W.Exec(`INSERT INTO user_avatars (user_id, hash, mime, img256, img64, updated_at) VALUES (?, '0123456789abcdef', 'image/png', x'00', x'00', 0)`, ann.ID); err != nil {
		t.Fatal(err)
	}
	home := page(t, s, c, "/")
	want := `src="/avatars/` + ann.ID + `/`
	i := strings.Index(home, "data-user-menu")
	if i < 0 || !strings.Contains(home[i:i+600], want) {
		t.Error("the header menu lacks the avatar picture")
	}
}
