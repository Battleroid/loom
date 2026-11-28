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
	"github.com/Battleroid/loom/internal/config"
	"github.com/Battleroid/loom/internal/share"
	"github.com/Battleroid/loom/internal/syncclient"
)

// admin reset-mfa removes every second factor of the account, ends its
// sessions and closes its sockets; the password stays.
func TestResetMFACLI(t *testing.T) {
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
		strings.NewReader("the password here\n"), &out, &errb, getenv); code != 0 {
		t.Fatalf("create: %d %s", code, errb.String())
	}
	ctx := context.Background()
	cfg, _ := config.Load(getenv)
	a, err := app.New(ctx, cfg, newLogger(&bytes.Buffer{}), app.Options{})
	if err != nil {
		t.Fatal(err)
	}
	u, _ := a.Accounts.Store().UserByUsername(ctx, "ann")
	if err := a.DB.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := a.Accounts.Sessions().Create(ctx, tx, u.ID, "", "test"); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO user_totp (user_id, secret, created_at) VALUES (?, x'00', 0)`, u.ID); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO recovery_codes (user_id, code_hash, created_at) VALUES (?, zeroblob(32), 0)`, u.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	p, err := a.Boards.Store().CreateProject(ctx, u.ID, "P", accounts.AuditEntry{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Boards.Store().CreateBoard(ctx, p.ID, u.ID, "B", accounts.AuditEntry{}); err != nil {
		t.Fatal(err)
	}
	hash := u.PasswordHash
	_ = a.Close()

	out.Reset()
	if code := run([]string{"admin", "reset-mfa", "--username", "ann"}, strings.NewReader(""), &out, &errb, getenv); code != 0 {
		t.Fatalf("reset-mfa: %d %s", code, errb.String())
	}
	if !strings.Contains(out.String(), "reset two-factor authentication of ann") {
		t.Errorf("output %q", out.String())
	}
	a, err = app.New(ctx, cfg, newLogger(&bytes.Buffer{}), app.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.Close() }()
	f, _ := a.Accounts.Store().Factors(ctx, u.ID)
	var sessions, audits int
	_ = a.DB.R.QueryRow(`SELECT count(*) FROM sessions WHERE user_id = ?`, u.ID).Scan(&sessions)
	_ = a.DB.R.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'user.mfa_reset' AND details LIKE '%cli%'`).Scan(&audits)
	if f.Any() || f.RecoveryLeft != 0 || sessions != 0 || audits != 1 {
		t.Errorf("factors %+v, sessions %d, audit rows %d", f, sessions, audits)
	}
	if u2, _ := a.Accounts.Store().User(ctx, u.ID); u2.PasswordHash != hash {
		t.Error("the password changed")
	}
	mu.Lock()
	n := len(kicks)
	mu.Unlock()
	if n == 0 || kicks[0].UserID != u.ID {
		t.Errorf("kicks: %+v", kicks)
	}
	if code := run([]string{"admin", "reset-mfa", "--username", "nobody"}, strings.NewReader(""), &out, &errb, getenv); code != 1 {
		t.Errorf("unknown user: %d", code)
	}
	if code := run([]string{"admin", "reset-mfa"}, strings.NewReader(""), &out, &errb, getenv); code != 2 {
		t.Errorf("no username: %d", code)
	}
}
