package mail

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"
)

// ErrQueueFull is returned by Queue.Send when the backlog is at capacity.
var ErrQueueFull = errors.New("mail: queue is full")

// Queue is the Sender the app uses with SMTP: Send hands the message to a
// background worker and returns at once, so a slow or down mail server never
// holds up a request. The worker retries temporary failures with a growing
// pause, then logs the failure and drops the message. The queue is in memory:
// a restart loses what has not been sent.
type Queue struct {
	next Sender
	log  *slog.Logger
	ch   chan queued

	// Tests shorten these.
	attempts int
	backoff  time.Duration

	mu      sync.Mutex
	started bool
	wg      sync.WaitGroup
}

type queued struct{ m Message }

// Queue sizes and retry policy.
const (
	QueueSize = 128
	Workers   = 2
	attempts  = 3
	backoff   = 20 * time.Second
	drainWait = 10 * time.Second
)

// NewQueue wraps next (normally an *SMTP). size <= 0 means QueueSize.
func NewQueue(next Sender, log *slog.Logger, size int) *Queue {
	if size <= 0 {
		size = QueueSize
	}
	return &Queue{next: next, log: log, ch: make(chan queued, size), attempts: attempts, backoff: backoff}
}

// Enabled implements Sender.
func (*Queue) Enabled() bool { return true }

// Send implements Sender: it queues m. It fails only for a message with no
// recipient or a full queue; delivery failures are logged by the worker.
func (q *Queue) Send(_ context.Context, m Message) error {
	if len(m.To) == 0 {
		return errors.New("mail: no recipients")
	}
	select {
	case q.ch <- queued{m: m}:
		return nil
	default:
		return ErrQueueFull
	}
}

// SendNow sends m through the underlying sender and returns its error,
// bypassing the queue: for the admin's test email, which must say whether
// mail works.
func (q *Queue) SendNow(ctx context.Context, m Message) error { return q.next.Send(ctx, m) }

// SendNow sends m and waits for the answer when s can (a Queue), and falls
// back to Send otherwise.
func SendNow(ctx context.Context, s Sender, m Message) error {
	if n, ok := s.(interface {
		SendNow(context.Context, Message) error
	}); ok {
		return n.SendNow(ctx, m)
	}
	return s.Send(ctx, m)
}

// Run delivers queued messages until ctx ends, then spends up to ten seconds
// on what is left.
func (q *Queue) Run(ctx context.Context) {
	q.mu.Lock()
	if q.started {
		q.mu.Unlock()
		return
	}
	q.started = true
	q.mu.Unlock()
	for range Workers {
		q.wg.Add(1)
		go q.work(ctx)
	}
	q.wg.Wait()
}

func (q *Queue) work(ctx context.Context) {
	defer q.wg.Done()
	for {
		select {
		case <-ctx.Done():
			q.drain(nil)
			return
		case it := <-q.ch:
			if ctx.Err() != nil { // both were ready: shutting down
				q.drain(&it)
				return
			}
			q.deliver(ctx, it.m)
		}
	}
}

// drain makes one try at first (if set) and what is queued, with no retries.
func (q *Queue) drain(first *queued) {
	ctx, cancel := context.WithTimeout(context.Background(), drainWait)
	defer cancel()
	if first != nil {
		if err := q.next.Send(ctx, first.m); err != nil {
			q.log.Warn("mail not sent at shutdown", "recipients", len(first.m.To), "err", err)
		}
	}
	for {
		select {
		case it := <-q.ch:
			if err := q.next.Send(ctx, it.m); err != nil {
				q.log.Warn("mail not sent at shutdown", "recipients", len(it.m.To), "err", err)
			}
		default:
			return
		}
	}
}

// deliver sends m, retrying temporary failures. The logs name the recipient
// count and the error, never the message: its body has a share token.
func (q *Queue) deliver(ctx context.Context, m Message) {
	for n := 1; ; n++ {
		err := q.next.Send(ctx, m)
		if err == nil {
			q.log.Debug("mail sent", "recipients", len(m.To))
			return
		}
		var se *SendError
		retry := !errors.As(err, &se) || se.Temporary
		if !retry || n >= q.attempts || ctx.Err() != nil {
			q.log.Error("mail not sent", "recipients", len(m.To), "attempts", n, "err", err)
			return
		}
		q.log.Warn("mail send failed, will retry", "recipients", len(m.To), "attempt", n, "err", err)
		t := time.NewTimer(time.Duration(n) * q.backoff)
		select {
		case <-ctx.Done():
			t.Stop()
			q.log.Error("mail not sent", "recipients", len(m.To), "attempts", n, "err", err)
			return
		case <-t.C:
		}
	}
}

// Pending reports how many messages wait in the queue (tests).
func (q *Queue) Pending() int { return len(q.ch) }
