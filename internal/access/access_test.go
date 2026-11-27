package access

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/db"
)

func TestResolve(t *testing.T) {
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "loom.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if _, err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := d.W.ExecContext(ctx, `
		INSERT INTO users (id, username, created_at, updated_at) VALUES ('ownerownerowner2', 'own', 0, 0), ('otherotherother2', 'oth', 0, 0);
		INSERT INTO projects (id, slug, name, owner_id, created_at) VALUES ('pppppppppppppppp', 'p', 'P', 'ownerownerowner2', 0);
		INSERT INTO boards (id, project_id, name, slug, created_at, updated_at) VALUES ('bbbbbbbbbbbbbbbb', 'pppppppppppppppp', 'B', 'b', 0, 0);
		INSERT INTO boards (id, project_id, name, slug, created_at, updated_at, deleted_at) VALUES ('dddddddddddddddd', 'pppppppppppppppp', 'D', 'd', 0, 0, 5);`); err != nil {
		t.Fatal(err)
	}
	rs := New(d)
	owner := &auth.Principal{UserID: "ownerownerowner2", Role: auth.RoleUser}
	other := &auth.Principal{UserID: "otherotherother2", Role: auth.RoleUser}
	admin := &auth.Principal{UserID: "adminadminadmin2", Role: auth.RoleAdmin}
	link := &ViewLink{LinkID: "llllllllllllllll", BoardID: "bbbbbbbbbbbbbbbb", Expires: time.Now().Add(time.Hour)}
	for _, c := range []struct {
		name string
		p    *auth.Principal
		v    *ViewLink
		want Role
	}{
		{"owner", owner, nil, Owner},
		{"admin", admin, nil, Owner},
		{"other", other, nil, None},
		{"anonymous", nil, nil, None},
		{"view link without a row", nil, link, None},
	} {
		got, err := rs.Resolve(ctx, c.p, c.v, "bbbbbbbbbbbbbbbb")
		if err != nil || got != c.want {
			t.Errorf("%s: %q %v, want %q", c.name, got, err, c.want)
		}
	}
	for _, id := range []string{"dddddddddddddddd", "nosuchboardaaaaa"} {
		if _, err := rs.Resolve(ctx, admin, nil, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v", id, err)
		}
	}
	_, b, err := rs.ResolveBoard(ctx, owner, nil, "bbbbbbbbbbbbbbbb")
	if err != nil || b.Name != "B" || b.ProjectName != "P" || b.OwnerID != owner.UserID {
		t.Errorf("board %+v %v", b, err)
	}
	if r, err := rs.ProjectRole(ctx, owner, "pppppppppppppppp"); err != nil || r != Owner {
		t.Errorf("project owner %q %v", r, err)
	}
	if r, _ := rs.ProjectRole(ctx, other, "pppppppppppppppp"); r != None {
		t.Errorf("project other %q", r)
	}
	if _, err := rs.ProjectRole(ctx, owner, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown project %v", err)
	}
}

func TestRoleOrder(t *testing.T) {
	if !Owner.AtLeast(Editor) || !Editor.AtLeast(Viewer) || Viewer.AtLeast(Editor) || None.AtLeast(Viewer) || None.AtLeast(None) {
		t.Error("AtLeast")
	}
	if Viewer.Max(Owner) != Owner || Editor.Max(None) != Editor {
		t.Error("Max")
	}
}
