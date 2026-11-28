package share

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/Battleroid/loom/internal/access"
	"github.com/Battleroid/loom/internal/syncclient"
	"github.com/Battleroid/loom/internal/tickets"
)

// Sidecar is the part of syncclient.Client the kicker needs.
type Sidecar interface {
	Kick(ctx context.Context, boardID string, k syncclient.Kick) error
}

// KickTimeout bounds one kick call. A down or slow sidecar is logged and
// never fails the request that changed access.
const KickTimeout = 3 * time.Second

// KickBackoff is the wait before each retry of a failed kick. A kick lost
// to a busy sidecar would leave a revoked socket open, so a failure is
// tried again (in the background) this many times, each retry judged by
// the access as it is then.
var KickBackoff = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second}

// Kicker tells the sidecar to close sockets whose access changed
// (docs/contracts.md, "Internal API: sync"). Every method runs after the
// change has committed, and logs failures instead of returning them.
//
// A ticket minted just before a change can still open a socket after the
// kick, until its exp (tickets.TTL). So every kick that takes access away
// or changes a role is sent again once that window has passed (Recheck),
// with the role as it is then: a socket that slipped in on an old ticket is
// closed, and one opened on a fresh ticket at worst reconnects once.
type Kicker struct {
	sc      Sidecar
	access  *access.Resolver
	store   *Store
	log     *slog.Logger
	recheck time.Duration
	backoff []time.Duration
	pending sync.WaitGroup // repeats and retries still to run
}

// Recheck is how long after a kick it is repeated: past the last moment a
// ticket minted before the change could still open a socket.
const Recheck = tickets.TTL + 2*time.Second

// NewKicker returns a kicker. sc may be nil (no sidecar: nothing is sent).
func NewKicker(sc Sidecar, rs *access.Resolver, st *Store, log *slog.Logger) *Kicker {
	return &Kicker{sc: sc, access: rs, store: st, log: log, recheck: Recheck, backoff: KickBackoff}
}

// SetRecheck changes the repeat delay; 0 turns repeats off (tests).
func (k *Kicker) SetRecheck(d time.Duration) { k.recheck = d }

// SetBackoff changes the retry delays; nil turns retries off (tests).
func (k *Kicker) SetBackoff(d []time.Duration) { k.backoff = d }

// Wait blocks until every scheduled repeat and retry has run, or ctx ends.
// The admin CLI calls it before exiting, so its kicks are not cut short.
func (k *Kicker) Wait(ctx context.Context) error {
	if k == nil {
		return nil
	}
	done := make(chan struct{})
	go func() { k.pending.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// later runs fn after d, counted in pending.
func (k *Kicker) later(d time.Duration, fn func()) {
	k.pending.Add(1)
	time.AfterFunc(d, func() {
		defer k.pending.Done()
		fn()
	})
}

func (k *Kicker) send(ctx context.Context, boardID string, kk syncclient.Kick) {
	if k == nil || k.sc == nil {
		return
	}
	if err := k.post(ctx, boardID, kk); err != nil {
		k.retry(boardID, kk, 0)
	}
	if k.recheck > 0 && !(kk.LinkID != "" && kk.NewRole != "") { // a guest-upgrade nudge needs no repeat
		k.later(k.recheck, func() { k.attempt(boardID, kk, 0) })
	}
}

// retry schedules retry n (0-based) of a failed kick, if any are left.
func (k *Kicker) retry(boardID string, kk syncclient.Kick, n int) {
	if n < len(k.backoff) {
		k.later(k.backoff[n], func() { k.attempt(boardID, kk, n+1) })
	}
}

// attempt sends a repeat or a retry, judged by the access now, and
// schedules retry n if it fails.
func (k *Kicker) attempt(boardID string, kk syncclient.Kick, n int) {
	if err := k.again(boardID, kk); err != nil {
		k.retry(boardID, kk, n)
	}
}

func (k *Kicker) post(ctx context.Context, boardID string, kk syncclient.Kick) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), KickTimeout)
	defer cancel()
	err := k.sc.Kick(ctx, boardID, kk)
	if err != nil {
		k.log.WarnContext(ctx, "sync kick failed", "board", boardID, "user", kk.UserID, "link", kk.LinkID, "all", kk.All, "err", err)
	}
	return err
}

// again sends a kick once more (a repeat after the ticket window, or a
// retry), judged by the access as it is now: a user is told their current
// role, and a board-wide close is sent only while the board is still gone.
func (k *Kicker) again(boardID string, kk syncclient.Kick) error {
	ctx := context.Background()
	switch {
	case kk.UserID != "":
		role, err := k.access.UserRole(ctx, kk.UserID, boardID)
		if err != nil {
			k.log.Warn("kick recheck", "board", boardID, "user", kk.UserID, "err", err)
			return err
		}
		kk.NewRole = string(role)
	case kk.All:
		if _, err := k.access.Resolve(ctx, nil, nil, boardID); !errors.Is(err, access.ErrNotFound) {
			return nil // the board is back (or unreadable): nothing to repeat
		}
	}
	return k.post(ctx, boardID, kk)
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

// Gone closes every socket on each board with 4004 (board gone): the
// boards were deleted with their project. A sidecar without "gone" closes
// them with 4003, which the canvas treats the same.
func (k *Kicker) Gone(ctx context.Context, boards []string) {
	each(boards, func(b string) { k.send(ctx, b, syncclient.Kick{All: true, Gone: true}) })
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
	gained := map[string]bool{}
	for p, was := range before {
		if after[p] != was {
			changed = append(changed, p)
			if was == access.None {
				gained[p.Board] = true
			}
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
	// Someone who had no role of their own may have the board open as a
	// view-link guest: that socket's ticket names the link, not the user, so
	// the kick above misses it. Nudge the board's guests (4012) to fetch a
	// fresh ticket, which now carries the new member's own role.
	for b := range gained {
		k.Guests(ctx, b)
	}
}

// Guests makes every view-link guest socket on boardID reconnect (4012 with
// newRole viewer): cheap, and their tickets come back the same unless the
// person now has a role of their own.
func (k *Kicker) Guests(ctx context.Context, boardID string) {
	if k == nil || k.sc == nil {
		return
	}
	links, err := k.store.LiveViewLinks(ctx, boardID)
	if err != nil {
		k.log.WarnContext(ctx, "kick guests: list links", "board", boardID, "err", err)
		return
	}
	for _, l := range links {
		k.send(ctx, boardID, syncclient.Kick{LinkID: l, NewRole: string(access.Viewer)})
	}
}

// Expired kicks the members an expired edit link's sweep changed. Their
// role was already gone for new tickets (access reads the link's expiry),
// so a before/after comparison would see nothing: every pair is told its
// role as it is now.
func (k *Kicker) Expired(ctx context.Context, pairs []Pair) {
	if k == nil {
		return
	}
	after := k.Snapshot(ctx, pairs)
	parallel(len(pairs), func(i int) {
		p := pairs[i]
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

// UserNow tells the sidecar userID's role as it is now on every live board:
// no role left closes their sockets (4003), any role makes them reconnect
// with a fresh ticket (4012). It needs no snapshot from before the change,
// so it suits changes that reach every board in ways that are awkward to
// predict: an SSO demotion, or a sign-out that leaves other sessions open
// (the signed-out browser then gets no ticket, the others reconnect once).
func (k *Kicker) UserNow(ctx context.Context, userID string) {
	if k == nil {
		return
	}
	boards, err := k.store.AllBoards(ctx)
	if err != nil {
		k.log.WarnContext(ctx, "kick user: list boards", "err", err)
		return
	}
	k.Expired(ctx, Pairs(boards, []string{userID}))
}
