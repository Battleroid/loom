package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/app"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/config"
	"github.com/Battleroid/loom/internal/share"
	"github.com/Battleroid/loom/internal/syncclient"
)

// A1 recovery: admin reset-password sets a new (temporary) password, ends
// every session of the account and closes its sockets.
func TestSecA1ResetPasswordCLI(t *testing.T) {
	var mu sync.Mutex
	var kicks []syncclient.Kick
	sc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var k syncclient.Kick
		_ = json.NewDecoder(r.Body).Decode(&k)
		mu.Lock()
		kicks = append(kicks, k)
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer sc.Close()
	old := tuneKicker
	tuneKicker = func(k *share.Kicker) { k.SetRecheck(20 * time.Millisecond) }
	defer func() { tuneKicker = old }()

	env := testEnv(t)
	env["LOOM_SYNC_INTERNAL_URL"] = sc.URL
	getenv := func(k string) string { return env[k] }
	var out, errb bytes.Buffer
	if code := run([]string{"admin", "create-user", "--username", "ann", "--keep-password", "--password-stdin"},
		strings.NewReader("the old password\n"), &out, &errb, getenv); code != 0 {
		t.Fatalf("create: %d %s", code, errb.String())
	}
	// A session and a live board, opened before the reset.
	ctx := context.Background()
	cfg, _ := config.Load(getenv)
	a, err := app.New(ctx, cfg, newLogger(&bytes.Buffer{}), app.Options{})
	if err != nil {
		t.Fatal(err)
	}
	u, _ := a.Accounts.Store().UserByUsername(ctx, "ann")
	if err := a.DB.Tx(ctx, func(tx *sql.Tx) error {
		_, err := a.Accounts.Sessions().Create(ctx, tx, u.ID, "", "test")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	p, err := a.Boards.Store().CreateProject(ctx, u.ID, "P", accounts.AuditEntry{})
	if err != nil {
		t.Fatal(err)
	}
	b, err := a.Boards.Store().CreateBoard(ctx, p.ID, u.ID, "B", accounts.AuditEntry{})
	if err != nil {
		t.Fatal(err)
	}
	_ = a.Close()

	out.Reset()
	errb.Reset()
	if code := run([]string{"admin", "reset-password", "--username", "ann", "--password-stdin"},
		strings.NewReader("a brand new password\n"), &out, &errb, getenv); code != 0 {
		t.Fatalf("reset: %d %s", code, errb.String())
	}
	a, err = app.New(ctx, cfg, newLogger(&bytes.Buffer{}), app.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.Close() }()
	u, _ = a.Accounts.Store().UserByUsername(ctx, "ann")
	if ok, _, _ := auth.VerifyPassword(ctx, u.PasswordHash, "a brand new password"); !ok {
		t.Error("new password not set")
	}
	var sessions, must, audits int
	_ = a.DB.R.QueryRow(`SELECT count(*) FROM sessions WHERE user_id = ?`, u.ID).Scan(&sessions)
	_ = a.DB.R.QueryRow(`SELECT must_change_password FROM users WHERE id = ?`, u.ID).Scan(&must)
	_ = a.DB.R.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'user.password_reset' AND details LIKE '%cli%'`).Scan(&audits)
	if sessions != 0 || must != 1 || audits != 1 {
		t.Errorf("sessions %d, must_change %d, audit rows %d", sessions, must, audits)
	}
	mu.Lock()
	got := append([]syncclient.Kick(nil), kicks...)
	mu.Unlock()
	if len(got) != 2 || got[0].UserID != u.ID || got[0].NewRole != "" || got[1].UserID != u.ID || got[1].NewRole != "owner" {
		// The kick, then its repeat after the ticket window, by the role then (she still owns the board).
		t.Errorf("kicks on %s: %+v", b.ID, got)
	}

	// --keep-password leaves the flag off; unknown users and bad usage fail.
	if code := run([]string{"admin", "reset-password", "--username", "ann", "--keep-password", "--password-stdin"},
		strings.NewReader("another long password"), &out, &errb, getenv); code != 0 {
		t.Fatalf("keep: %d %s", code, errb.String())
	}
	_ = a.DB.R.QueryRow(`SELECT must_change_password FROM users WHERE id = ?`, u.ID).Scan(&must)
	if must != 0 {
		t.Error("--keep-password still set must_change_password")
	}
	if code := run([]string{"admin", "reset-password", "--username", "nobody", "--password-stdin"}, strings.NewReader("a long enough password"), &out, &errb, getenv); code != 1 {
		t.Errorf("unknown user: %d", code)
	}
	for _, args := range [][]string{{"admin", "reset-password", "--username", "ann"}, {"admin", "reset-password", "--password-stdin"}} {
		if code := run(args, strings.NewReader("a long enough password"), &out, &errb, getenv); code != 2 {
			t.Errorf("%v: %d", args, code)
		}
	}
}
