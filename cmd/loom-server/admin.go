package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/app"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/config"
	"github.com/Battleroid/loom/internal/share"
)

func admin(args []string, stdin io.Reader, stdout, stderr io.Writer, getenv func(string) string) error {
	if len(args) == 0 {
		return usageError{"admin needs a subcommand"}
	}
	switch args[0] {
	case "create-user":
		return createUser(args[1:], stdin, stdout, stderr, getenv)
	case "reset-password":
		return resetPassword(args[1:], stdin, stdout, stderr, getenv)
	case "reset-mfa":
		return resetMFA(args[1:], stdout, stderr, getenv)
	default:
		return usageError{fmt.Sprintf("unknown admin command %q", args[0])}
	}
}

// createUser: admin create-user --username U [--email E] [--admin] [--keep-password] --password-stdin.
// The account must change the password at its first sign-in (it is a
// temporary one the admin hands over) unless --keep-password is given.
// The password comes from stdin only (never argv, which other users can
// see in the process list); one line, the trailing newline dropped.
func createUser(args []string, stdin io.Reader, stdout, stderr io.Writer, getenv func(string) string) error {
	fs := flag.NewFlagSet("create-user", flag.ContinueOnError)
	fs.SetOutput(stderr)
	username := fs.String("username", "", "username (1-32 letters, digits, '.', '_', '-')")
	email := fs.String("email", "", "email address (optional; counted as verified)")
	isAdmin := fs.Bool("admin", false, "make the user a site admin")
	pwStdin := fs.Bool("password-stdin", false, "read the password from stdin")
	keep := fs.Bool("keep-password", false, "don't make the user change the password at the first sign-in")
	if err := fs.Parse(args); err != nil {
		return usageError{err.Error()}
	}
	if *username == "" || !*pwStdin || fs.NArg() > 0 {
		return usageError{"create-user needs --username and --password-stdin"}
	}
	if err := accounts.ValidUsername(*username); err != nil {
		return err
	}
	mail := strings.TrimSpace(*email)
	if mail != "" {
		var err error
		if mail, err = accounts.NormalizeEmail(mail); err != nil {
			return err
		}
	}
	password, err := readPassword(stdin)
	if err != nil {
		return err
	}

	cfg, err := config.Load(getenv)
	if err != nil {
		return err
	}
	ctx := context.Background()
	a, err := app.New(ctx, cfg, newLogger(io.Discard), app.Options{})
	if err != nil {
		return err
	}
	defer func() { _ = a.Close() }()
	hash, err := auth.HashPassword(ctx, password)
	if err != nil {
		return err
	}
	role := auth.RoleUser
	if *isAdmin {
		role = auth.RoleAdmin
	}
	u, err := a.Accounts.Store().CreateUser(ctx, accounts.NewUser{
		Username: *username, Email: mail, EmailVerified: mail != "", PasswordHash: hash, Role: role,
		MustChangePassword: !*keep,
	}, accounts.CLIActor())
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stdout, "created %s %s (%s)\n", u.Role, u.Username, u.ID)
	return nil
}

// readPassword reads one line from stdin (never argv, which other users
// can see in the process list), drops the trailing newline and checks the
// password policy.
func readPassword(stdin io.Reader) (string, error) {
	line, err := bufio.NewReader(io.LimitReader(stdin, auth.MaxPasswordLen+2)).ReadString('\n')
	if err != nil && err != io.EOF {
		return "", err
	}
	password := strings.TrimRight(line, "\r\n")
	if err := auth.CheckPassword(password); err != nil {
		return "", err
	}
	return password, nil
}

// kickWait bounds how long reset-password waits for its kicks: the repeat
// after the ticket window (share.Recheck) plus a few retries.
const kickWait = share.Recheck + 20*time.Second

// tuneKicker adjusts the CLI's kicker before use (tests shorten its delays).
var tuneKicker = func(*share.Kicker) {}

// resetPassword: admin reset-password --username U [--keep-password] --password-stdin.
// The recovery path for a forgotten or compromised password: it sets the
// new password, which the user must change at the next sign-in unless
// --keep-password is given, ends every session of the account and closes
// its sockets. Kicks need the sync sidecar (LOOM_SYNC_INTERNAL_URL); one
// that can't be reached is reported and doesn't fail the reset.
func resetPassword(args []string, stdin io.Reader, stdout, stderr io.Writer, getenv func(string) string) error {
	fs := flag.NewFlagSet("reset-password", flag.ContinueOnError)
	fs.SetOutput(stderr)
	username := fs.String("username", "", "the account's username")
	pwStdin := fs.Bool("password-stdin", false, "read the new password from stdin")
	keep := fs.Bool("keep-password", false, "don't make the user change the password at the next sign-in")
	if err := fs.Parse(args); err != nil {
		return usageError{err.Error()}
	}
	if *username == "" || !*pwStdin || fs.NArg() > 0 {
		return usageError{"reset-password needs --username and --password-stdin"}
	}
	password, err := readPassword(stdin)
	if err != nil {
		return err
	}
	cfg, err := config.Load(getenv)
	if err != nil {
		return err
	}
	ctx := context.Background()
	a, err := app.New(ctx, cfg, newLogger(stderr), app.Options{})
	if err != nil {
		return err
	}
	defer func() { _ = a.Close() }()
	u, err := a.Accounts.Store().UserByUsername(ctx, strings.TrimSpace(*username))
	if errors.Is(err, accounts.ErrNotFound) {
		return fmt.Errorf("no user %q", *username)
	}
	if err != nil {
		return err
	}
	hash, err := auth.HashPassword(ctx, password)
	if err != nil {
		return err
	}
	if err := a.Accounts.Store().ResetPassword(ctx, u.ID, hash, !*keep, accounts.CLIActor()); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stdout, "reset the password of %s (%s); its sessions are ended\n", u.Username, u.ID)
	// Close the account's open boards, then stay for the repeat after the
	// ticket window: a ticket minted just before the reset could still open
	// a socket until then.
	k := a.Share.Kicker()
	tuneKicker(k)
	k.User(ctx, u.ID)
	wctx, cancel := context.WithTimeout(ctx, kickWait)
	defer cancel()
	if err := k.Wait(wctx); err != nil {
		_, _ = fmt.Fprintln(stderr, "loom-server: some socket kicks are still pending; reload the user's open boards if they stay open")
	}
	return nil
}

// resetMFA: admin reset-mfa --username U. The recovery path for someone who
// lost their second factors: it removes the account's passkeys,
// authenticator app and recovery codes, ends every session and closes its
// sockets, like reset-password. Shell access to the server is the proof.
// The password stays; the next sign-in needs only it (and, under
// LOOM_REQUIRE_MFA, sets a factor up again).
func resetMFA(args []string, stdout, stderr io.Writer, getenv func(string) string) error {
	fs := flag.NewFlagSet("reset-mfa", flag.ContinueOnError)
	fs.SetOutput(stderr)
	username := fs.String("username", "", "the account's username")
	if err := fs.Parse(args); err != nil {
		return usageError{err.Error()}
	}
	if *username == "" || fs.NArg() > 0 {
		return usageError{"reset-mfa needs --username"}
	}
	cfg, err := config.Load(getenv)
	if err != nil {
		return err
	}
	ctx := context.Background()
	a, err := app.New(ctx, cfg, newLogger(stderr), app.Options{})
	if err != nil {
		return err
	}
	defer func() { _ = a.Close() }()
	u, err := a.Accounts.Store().UserByUsername(ctx, strings.TrimSpace(*username))
	if errors.Is(err, accounts.ErrNotFound) {
		return fmt.Errorf("no user %q", *username)
	}
	if err != nil {
		return err
	}
	if err := a.Accounts.Store().ResetMFA(ctx, u.ID, accounts.CLIActor()); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stdout, "reset two-factor authentication of %s (%s); its sessions are ended\n", u.Username, u.ID)
	k := a.Share.Kicker()
	tuneKicker(k)
	k.User(ctx, u.ID)
	wctx, cancel := context.WithTimeout(ctx, kickWait)
	defer cancel()
	if err := k.Wait(wctx); err != nil {
		_, _ = fmt.Fprintln(stderr, "loom-server: some socket kicks are still pending; reload the user's open boards if they stay open")
	}
	return nil
}
