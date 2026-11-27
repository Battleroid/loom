package share

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/Battleroid/loom/internal/access"
	"github.com/Battleroid/loom/internal/syncclient"
)

// Sidecar is the part of syncclient.Client the kicker needs.
type Sidecar interface {
	Kick(ctx context.Context, boardID string, k syncclient.Kick) error
}

// KickTimeout bounds one kick call. A down or slow sidecar is logged and
// never fails the request that changed access.
const KickTimeout = 3 * time.Second

// Kicker tells the sidecar to close sockets whose access changed
// (docs/contracts.md, "Internal API: sync"). Every method runs after the
// change has committed, and logs failures instead of returning them.
type Kicker struct {
	sc     Sidecar
	access *access.Resolver
	store  *Store
	log    *slog.Logger
}

// NewKicker returns a kicker. sc may be nil (no sidecar: nothing is sent).
func NewKicker(sc Sidecar, rs *access.Resolver, st *Store, log *slog.Logger) *Kicker {
	return &Kicker{sc: sc, access: rs, store: st, log: log}
}

func (k *Kicker) send(ctx context.Context, boardID string, kk syncclient.Kick) {
	if k == nil || k.sc == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), KickTimeout)
	defer cancel()
	if err := k.sc.Kick(ctx, boardID, kk); err != nil {
		k.log.WarnContext(ctx, "sync kick failed", "board", boardID, "user", kk.UserID, "link", kk.LinkID, "all", kk.All, "err", err)
	}
}

// parallel runs fn(0..n-1), a few at a time.
func parallel(n int, fn func(int)) {
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			fn(i)
		}()
	}
	wg.Wait()
}

func each(boards []string, fn func(string)) { parallel(len(boards), func(i int) { fn(boards[i]) }) }

// Board closes every socket on boardID (4003): it was deleted.
func (k *Kicker) Board(ctx context.Context, boardID string) {
	k.send(ctx, boardID, syncclient.Kick{All: true})
}

// Project closes every socket on every board of the project (archived).
func (k *Kicker) Project(ctx context.Context, boards []string) {
	each(boards, func(b string) { k.Board(ctx, b) })
}

// Link closes the anonymous sockets that came through a view link (4003).
func (k *Kicker) Link(ctx context.Context, boardID, linkID string) {
	k.send(ctx, boardID, syncclient.Kick{LinkID: linkID})
}

// Pair is one user on one board.
type Pair struct{ Board, User string }

// Roles is a snapshot of effective roles, taken before a change.
type Roles map[Pair]access.Role

// Snapshot reads the effective role of every (board, user) pair.
func (k *Kicker) Snapshot(ctx context.Context, pairs []Pair) Roles {
	if k == nil {
		return nil
	}
	out := make(Roles, len(pairs))
	for _, p := range pairs {
		r, err := k.access.UserRole(ctx, p.User, p.Board)
		if err != nil {
			k.log.WarnContext(ctx, "role snapshot", "board", p.Board, "user", p.User, "err", err)
		}
		out[p] = r
	}
	return out
}

// Pairs makes pairs for one user on many boards, or many users on one.
func Pairs(boards, users []string) []Pair {
	var out []Pair
	for _, b := range boards {
		for _, u := range users {
			out = append(out, Pair{b, u})
		}
	}
	return out
}

// Changed compares each pair's role now with before and kicks the ones
// that changed: no role left closes with 4003, a different role with 4012
// (newRole), so the client fetches a ticket with the new role.
func (k *Kicker) Changed(ctx context.Context, before Roles) {
	if k == nil {
		return
	}
	pairs := make([]Pair, 0, len(before))
	for p := range before {
		pairs = append(pairs, p)
	}
	after := k.Snapshot(ctx, pairs)
	var changed []Pair
	for p, was := range before {
		if after[p] != was {
			changed = append(changed, p)
		}
	}
	parallel(len(changed), func(i int) {
		p := changed[i]
		kk := syncclient.Kick{UserID: p.User}
		if now := after[p]; now != access.None {
			kk.NewRole = string(now)
		}
		k.send(ctx, p.Board, kk)
	})
}

// User closes userID's sockets on every live board (4003): the account was
// disabled.
func (k *Kicker) User(ctx context.Context, userID string) {
	if k == nil {
		return
	}
	boards, err := k.store.AllBoards(ctx)
	if err != nil {
		k.log.WarnContext(ctx, "kick user: list boards", "err", err)
		return
	}
	each(boards, func(b string) { k.send(ctx, b, syncclient.Kick{UserID: userID}) })
}

// UserEverywhere snapshots userID's role on every live board, for changes
// that reach all of them (site admin promotion or demotion). Pass the
// result to Changed afterwards.
func (k *Kicker) UserEverywhere(ctx context.Context, userID string) Roles {
	if k == nil {
		return nil
	}
	boards, err := k.store.AllBoards(ctx)
	if err != nil {
		k.log.WarnContext(ctx, "kick user: list boards", "err", err)
		return nil
	}
	return k.Snapshot(ctx, Pairs(boards, []string{userID}))
}
