// Package purge removes soft-deleted boards for good once they have been
// deleted for LOOM_DELETED_BOARD_RETENTION (default 30 days). Deleting a
// board (DELETE /api/boards/{id}) only sets deleted_at, so an owner's
// mistake can still be undone by hand; after the retention the board goes
// with its doc, updates, refs, links, members and media rows, every media
// blob no other board uses, and the link previews only it showed
// (docs/contracts.md, "Media", Storage and GC).
package purge

import (
	"context"
	"log/slog"
	"time"

	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/db"
)

// Media is the part of media.Service the purge uses.
type Media interface {
	PurgeBoard(ctx context.Context, boardID string) (purged bool, rows, blobs int, err error)
}

// Unfurls is the part of unfurl.Service the purge uses.
type Unfurls interface {
	BoardUnfurls(ctx context.Context, boardID string) ([]string, error)
	Collect(ctx context.Context, ids []string) (int, error)
}

// Deps are the purge's dependencies.
type Deps struct {
	DB        *db.DB
	Log       *slog.Logger
	Media     Media
	Unfurls   Unfurls
	Retention time.Duration // 0: never purge
	Interval  time.Duration // default 1 h
	Now       func() time.Time
}

// Purger runs the purge.
type Purger struct{ d Deps }

// New builds a purger.
func New(d Deps) *Purger {
	if d.Interval <= 0 {
		d.Interval = time.Hour
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	return &Purger{d: d}
}

// Stats counts what one sweep did.
type Stats struct{ Boards, Media, Blobs, Unfurls int }

// Run sweeps every Interval until ctx ends. With no retention it does
// nothing.
func (p *Purger) Run(ctx context.Context) {
	if p.d.Retention <= 0 {
		return
	}
	t := time.NewTicker(p.d.Interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			st, err := p.Sweep(ctx)
			if err != nil {
				p.d.Log.ErrorContext(ctx, "board purge", "err", err)
			}
			if st != (Stats{}) {
				p.d.Log.InfoContext(ctx, "board purge", "boards", st.Boards, "media", st.Media, "blobs", st.Blobs, "unfurls", st.Unfurls)
			}
		}
	}
}

// Sweep purges every board deleted at least Retention ago.
func (p *Purger) Sweep(ctx context.Context) (Stats, error) {
	var st Stats
	if p.d.Retention <= 0 {
		return st, nil
	}
	cut := db.Millis(p.d.Now().Add(-p.d.Retention))
	rows, err := p.d.DB.R.QueryContext(ctx, `SELECT id FROM boards WHERE deleted_at IS NOT NULL AND deleted_at <= ? ORDER BY deleted_at LIMIT 500`, cut)
	if err != nil {
		return st, err
	}
	var boards []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return st, err
		}
		boards = append(boards, id)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return st, err
	}
	for _, b := range boards {
		// The previews it showed, read before the cascade forgets them.
		unfurls, err := p.d.Unfurls.BoardUnfurls(ctx, b)
		if err != nil {
			return st, err
		}
		purged, media, blobs, err := p.d.Media.PurgeBoard(ctx, b)
		if err != nil {
			return st, err
		}
		if !purged {
			continue
		}
		st.Boards++
		_ = accounts.NewStore(p.d.DB).Audit(ctx, accounts.AuditEntry{Action: "board.purge", Target: "board:" + b, Details: map[string]any{"via": "retention"}})
		st.Media += media
		st.Blobs += blobs
		n, err := p.d.Unfurls.Collect(ctx, unfurls)
		st.Unfurls += n
		if err != nil {
			return st, err
		}
	}
	return st, nil
}
