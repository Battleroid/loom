// Package keys implements personal API keys (docs/api.md): the loom_…
// bearer tokens, their scopes, the bearer verifier the web layer calls
// (auth.BearerVerifier), its rate limits, and the key management API under
// /api/me/keys that the Settings › API keys section uses.
//
// A key works only on routes declared with web.Scope, and only with the
// scopes it carries. It never stands in for a session: the router refuses
// it everywhere else, and keys are managed from a browser session only.
package keys

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/clientip"
	"github.com/Battleroid/loom/internal/db"
	"github.com/Battleroid/loom/internal/ratelimit"
	"github.com/Battleroid/loom/internal/web"
)

// Deps are the service's dependencies.
type Deps struct {
	DB     *db.DB
	Log    *slog.Logger
	Errors *web.ErrorPages
	Now    func() time.Time // nil: time.Now
}

// Service is the keys feature.
type Service struct {
	d     Deps
	log   *slog.Logger
	now   func() time.Time
	store *Store
	limit *ratelimit.Limiter // per key
	bad   *ratelimit.Limiter // invalid tokens, per client address
	cmp   func(want []byte, token string) bool
}

// Rate limits (docs/contracts.md).
const (
	// KeyRate requests a minute per key, with as large a burst.
	KeyRate = 120
	// BadTokenRate invalid tokens a minute per client address (an IPv6 /64),
	// with as large a burst. Past it, every bearer request from there is
	// refused before the database is asked, valid keys included.
	BadTokenRate = 20
	// flushEvery is how often batched last use reaches the database.
	flushEvery = 30 * time.Second
)

// New builds the service.
func New(d Deps) *Service {
	s := &Service{d: d, log: d.Log, now: d.Now, cmp: matchHash}
	if s.log == nil {
		s.log = slog.New(slog.DiscardHandler)
	}
	if s.now == nil {
		s.now = time.Now
	}
	s.store = NewStore(d.DB, s.now)
	s.limit = ratelimit.New(KeyRate, time.Minute, KeyRate).WithClock(s.now)
	s.bad = ratelimit.New(BadTokenRate, time.Minute, BadTokenRate).WithClock(s.now)
	return s
}

// Store returns the key store.
func (s *Service) Store() *Store { return s.store }

// Run flushes batched last use every 30 seconds until ctx ends, then once more.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(flushEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			if err := s.store.Flush(context.WithoutCancel(ctx)); err != nil {
				s.log.Warn("key use flush", "err", err)
			}
			return
		case <-t.C:
			if err := s.store.Flush(ctx); err != nil {
				s.log.Warn("key use flush", "err", err)
			}
		}
	}
}

// VerifyBearer implements auth.BearerVerifier. A malformed token is refused
// before any lookup; an unknown one is compared against a dummy hash, so
// it costs the same as a known one. Unknown, revoked and expired keys, and
// keys of disabled users, all give auth.ErrInvalidCredentials. An address
// that sent too many invalid tokens, and a key over its budget, get an
// *auth.RateLimitError.
func (s *Service) VerifyBearer(r *http.Request, token string) (*auth.Principal, error) {
	ctx := r.Context()
	ip := clientip.From(ctx)
	ipKey := clientip.LimitKey(ip)
	// The gate only looks: a token is taken and given straight back, so valid
	// requests in flight together never spend the budget. Only a failure
	// is charged.
	if ok, wait := s.bad.Allow(ipKey); !ok {
		return nil, &auth.RateLimitError{Wait: wait, BadTokens: true}
	}
	s.bad.Refund(ipKey)
	k, err := s.verify(ctx, token)
	if err != nil {
		s.bad.Allow(ipKey)
		return nil, err
	}
	if ok, wait := s.limit.Allow("key:" + k.ID); !ok {
		return nil, &auth.RateLimitError{Wait: wait}
	}
	addr := ""
	if ip.IsValid() {
		addr = ip.Unmap().String()
	}
	s.store.touch(k, s.now(), addr)
	return &auth.Principal{
		UserID:   k.UserID,
		Username: k.username,
		Role:     auth.RoleUser, // a key is never an admin, whoever owns it
		KeyID:    k.ID,
		Scopes:   append([]auth.Scope(nil), k.Scopes...),
	}, nil
}

func (s *Service) verify(ctx context.Context, token string) (*Key, error) {
	if !WellFormed(token) {
		return nil, auth.ErrInvalidCredentials
	}
	k, err := s.store.byHash(ctx, hashToken(token))
	want := dummyHash[:]
	if err == nil {
		want = k.hash
	}
	match := s.cmp(want, token) // the same work whether or not the key exists
	if err != nil {
		if !errors.Is(err, ErrNotFound) {
			s.log.ErrorContext(ctx, "key lookup", "err", err)
		}
		return nil, auth.ErrInvalidCredentials
	}
	if !match || k.Status(s.now()) != StatusActive || !k.ownerActive || len(k.Scopes) == 0 {
		return nil, auth.ErrInvalidCredentials
	}
	return k, nil
}
