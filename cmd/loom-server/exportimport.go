package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/app"
	"github.com/Battleroid/loom/internal/config"
	"github.com/Battleroid/loom/internal/exportimport"
	"github.com/Battleroid/loom/internal/web"
)

// exportImport runs `export` and `import` (docs/export-format.md) against
// the database directly. Export still asks the sidecar to flush each board
// when it is reachable; import needs it to rebuild the boards' Yjs state.
func exportImport(cmd string, args []string, stdout, stderr io.Writer, getenv func(string) string) error {
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	project := fs.String("project", "", "project id or slug (export)")
	out := fs.String("out", "", "file to write (export)")
	perms := fs.Bool("include-permissions", false, "add members and share-link metadata (export)")
	staleOK := fs.Bool("stale-ok", false, "export the last snapshot when the sync service can't flush newer edits (export)")
	owner := fs.String("owner", "", "username who will own the imported project (import)")
	addMembers := fs.Bool("add-members", false, "add the export's members that match local accounts (import)")
	if err := fs.Parse(args); err != nil {
		return usageError{err.Error()}
	}
	switch {
	case cmd == "export" && (*project == "" || *out == "" || fs.NArg() > 0):
		return usageError{"export needs --project and --out"}
	case cmd == "import" && (*owner == "" || fs.NArg() != 1):
		return usageError{"import needs --owner and one file"}
	}

	cfg, err := config.Load(getenv)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log := newLogger(stderr)
	a, err := app.New(ctx, cfg, log, app.Options{})
	if err != nil {
		return err
	}
	defer func() { _ = a.Close() }()
	maxImport, err := exportimport.MaxImportFromEnv(getenv)
	if err != nil {
		return fmt.Errorf("LOOM_MAX_IMPORT: %w", err)
	}
	svc := exportimport.New(exportimport.Deps{DB: a.DB, Log: log, Access: a.Access, Cfg: cfg, Sync: a.Sync, Media: a.Media, MaxImport: maxImport})

	if cmd == "export" {
		return runExport(ctx, svc, *project, *out, exportimport.ExportOptions{Permissions: *perms, StaleOK: *staleOK}, stdout)
	}
	u, err := a.Accounts.Store().UserByUsername(ctx, *owner)
	if err != nil {
		return fmt.Errorf("owner %q: %w", *owner, err)
	}
	res, err := svc.Import(ctx, fs.Arg(0), exportimport.Importer{ID: u.ID, Actor: accounts.CLIActor()}, exportimport.ImportOptions{AddMembers: *addMembers})
	if err != nil {
		return cliErr(err)
	}
	_, _ = fmt.Fprintf(stdout, "imported %q as project %s (%s): %d boards, %d media, %d link previews\n",
		res.Project.Name, res.Project.ID, res.Project.Slug, len(res.Boards), res.Media, res.Unfurls)
	for _, m := range res.Members {
		state := "no local account"
		switch {
		case m.Added:
			state = "added"
		case m.Local != nil:
			state = "matches @" + m.Local.Username + "; not added (use --add-members)"
		}
		where := "project"
		if m.Board != "" {
			where = "board " + m.Board
		}
		_, _ = fmt.Fprintf(stdout, "member %s (%s on %s): %s\n", m.Username, m.Role, where, state)
	}
	return nil
}

func runExport(ctx context.Context, svc *exportimport.Service, project, out string, opts exportimport.ExportOptions, stdout io.Writer) error {
	plan, err := svc.PrepareExport(ctx, project, opts)
	if err != nil {
		return cliErr(err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(out), ".loom-export-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if err := plan.Write(ctx, tmp); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), out); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stdout, "exported project %s to %s\n", plan.Slug(), out)
	return nil
}

// cliErr keeps the sentence of an API error.
func cliErr(err error) error {
	var ae *web.APIError
	if errors.As(err, &ae) {
		return errors.New(ae.Msg)
	}
	return err
}
