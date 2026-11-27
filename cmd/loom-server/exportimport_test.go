package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/app"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/boards"
	"github.com/Battleroid/loom/internal/config"
)

// fakeSidecar answers flush, and encode/project by wrapping the projection.
func fakeSidecar(t *testing.T) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/flush"):
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/internal/encode":
			var in struct{ Projection json.RawMessage }
			_ = json.NewDecoder(r.Body).Decode(&in)
			_ = json.NewEncoder(w).Encode(map[string]string{"state": base64.StdEncoding.EncodeToString(in.Projection)})
		case r.URL.Path == "/internal/project":
			var in struct{ State string }
			_ = json.NewDecoder(r.Body).Decode(&in)
			b, _ := base64.StdEncoding.DecodeString(in.State)
			_ = json.NewEncoder(w).Encode(map[string]any{"projection": json.RawMessage(b), "refs": map[string][]string{"media": {}, "unfurls": {}}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestExportImportCLI(t *testing.T) {
	src, dst := testEnv(t), testEnv(t)
	src["LOOM_SYNC_INTERNAL_URL"] = fakeSidecar(t)
	dst["LOOM_SYNC_INTERNAL_URL"] = src["LOOM_SYNC_INTERNAL_URL"]
	ctx := context.Background()
	open := func(env map[string]string) *app.App {
		cfg, err := config.Load(func(k string) string { return env[k] })
		if err != nil {
			t.Fatal(err)
		}
		a, err := app.New(ctx, cfg, newLogger(&bytes.Buffer{}), app.Options{})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	a := open(src)
	u, _ := a.Accounts.Store().CreateUser(ctx, accounts.NewUser{Username: "ann", Role: auth.RoleUser}, accounts.AuditEntry{})
	p, _ := boards.NewStore(a.DB).CreateProject(ctx, u.ID, "Field trip", accounts.AuditEntry{})
	_, _ = boards.NewStore(a.DB).CreateBoard(ctx, p.ID, u.ID, "Day one", accounts.AuditEntry{})
	_ = a.Close()

	out := filepath.Join(t.TempDir(), "trip.zip")
	var so, se bytes.Buffer
	if code := run([]string{"export", "--project", p.Slug, "--out", out}, nil, &so, &se, func(k string) string { return src[k] }); code != 0 {
		t.Fatalf("export: %d %s", code, se.String())
	}
	b := open(dst)
	_, _ = b.Accounts.Store().CreateUser(ctx, accounts.NewUser{Username: "riley", Role: auth.RoleUser}, accounts.AuditEntry{})
	_ = b.Close()
	so.Reset()
	if code := run([]string{"import", "--owner", "riley", out}, nil, &so, &se, func(k string) string { return dst[k] }); code != 0 {
		t.Fatalf("import: %d %s", code, se.String())
	}
	if !strings.Contains(so.String(), `imported "Field trip"`) || !strings.Contains(so.String(), "1 boards") {
		t.Fatalf("import output %q", so.String())
	}
	if code := run([]string{"import", out}, nil, &so, &se, func(k string) string { return dst[k] }); code != 2 {
		t.Fatalf("import without --owner: %d", code)
	}
}
