package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/app"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/config"
)

func admin(args []string, stdin io.Reader, stdout, stderr io.Writer, getenv func(string) string) error {
	if len(args) == 0 {
		return usageError{"admin needs a subcommand"}
	}
	switch args[0] {
	case "create-user":
		return createUser(args[1:], stdin, stdout, stderr, getenv)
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
	line, err := bufio.NewReader(io.LimitReader(stdin, auth.MaxPasswordLen+2)).ReadString('\n')
	if err != nil && err != io.EOF {
		return err
	}
	password := strings.TrimRight(line, "\r\n")
	if err := auth.CheckPassword(password); err != nil {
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
