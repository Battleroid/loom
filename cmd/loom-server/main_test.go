package main

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/app"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/config"
)

func testEnv(t *testing.T) map[string]string {
	return map[string]string{
		"LOOM_PUBLIC_URL":  "http://127.0.0.1:8080",
		"LOOM_SECRET_KEY":  strings.Repeat("k", 32),
		"LOOM_SYNC_SECRET": strings.Repeat("s", 32),
		"LOOM_DATA_DIR":    t.TempDir(),
	}
}

func TestCreateUser(t *testing.T) {
	env := testEnv(t)
	getenv := func(k string) string { return env[k] }
	var out, errb bytes.Buffer
	code := run([]string{"admin", "create-user", "--username", "riley", "--email", "riley@example.com", "--admin", "--password-stdin"},
		strings.NewReader("a long enough password\n"), &out, &errb, getenv)
	if code != 0 || !strings.HasPrefix(out.String(), "created admin riley (") {
		t.Fatalf("code %d out %q err %q", code, out.String(), errb.String())
	}
	cfg, _ := config.Load(getenv)
	a, err := app.New(context.Background(), cfg, newLogger(&bytes.Buffer{}), app.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.Close() }()
	u, err := a.Accounts.Store().UserByUsername(context.Background(), "riley")
	if err != nil || u.Role != auth.RoleAdmin || u.Email != "riley@example.com" || u.EmailVerifiedAt == nil {
		t.Fatalf("user %+v %v", u, err)
	}
	if ok, _, _ := auth.VerifyPassword(context.Background(), u.PasswordHash, "a long enough password"); !ok {
		t.Error("password not stored")
	}
	// A user exists now: setup is closed.
	if _, ok, _ := a.Accounts.SetupURL(context.Background()); ok {
		t.Error("setup offered after create-user")
	}
	var n int
	_ = a.DB.R.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'user.create' AND details LIKE '%cli%'`).Scan(&n)
	if n != 1 {
		t.Errorf("audit rows %d", n)
	}
	// A CLI user has a temporary password; --keep-password keeps it.
	if code := run([]string{"admin", "create-user", "--username", "kit", "--keep-password", "--password-stdin"}, strings.NewReader("a long enough password"), &out, &errb, getenv); code != 0 {
		t.Fatalf("keep-password: %d %q", code, errb.String())
	}
	for name, want := range map[string]int{"riley": 1, "kit": 0} {
		var must int
		_ = a.DB.R.QueryRow(`SELECT must_change_password FROM users WHERE username = ?`, name).Scan(&must)
		if must != want {
			t.Errorf("%s must_change_password %d, want %d", name, must, want)
		}
	}
	// The same name again fails.
	if code := run([]string{"admin", "create-user", "--username", "Riley", "--password-stdin"}, strings.NewReader("a long enough password"), &out, &errb, getenv); code != 1 || !strings.Contains(errb.String(), accounts.ErrUsernameTaken.Error()) {
		t.Errorf("duplicate: %d %q", code, errb.String())
	}
}

func TestCreateUserUsage(t *testing.T) {
	env := testEnv(t)
	getenv := func(k string) string { return env[k] }
	for _, args := range [][]string{
		{"admin"},
		{"admin", "nope"},
		{"admin", "create-user", "--username", "x"},  // no --password-stdin
		{"admin", "create-user", "--password-stdin"}, // no username
		{"admin", "create-user", "--password", "x"},  // no such flag
		{"bogus"},
	} {
		var out, errb bytes.Buffer
		if code := run(args, strings.NewReader("pw"), &out, &errb, getenv); code != 2 {
			t.Errorf("%v: code %d", args, code)
		}
	}
	var out, errb bytes.Buffer
	if code := run([]string{"admin", "create-user", "--username", "x", "--password-stdin"}, strings.NewReader("short\n"), &out, &errb, getenv); code != 1 {
		t.Errorf("short password: %d", code)
	}
}

func TestHealthcheck(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok\n")) })
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	var out, errb bytes.Buffer
	if code := run([]string{"healthcheck"}, nil, &out, &errb, func(k string) string {
		if k == "LOOM_LISTEN" {
			return ":" + port
		}
		return ""
	}); code != 0 {
		t.Fatalf("healthcheck: %d %s", code, errb.String())
	}
	_ = srv.Close()
	if code := run([]string{"healthcheck"}, nil, &out, &errb, func(k string) string {
		if k == "LOOM_LISTEN" {
			return "127.0.0.1:" + port
		}
		return ""
	}); code != 1 {
		t.Errorf("healthcheck against nothing: %d", code)
	}
}
