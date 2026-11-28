package auth

import (
	"errors"
	"net/http"
	"slices"
	"time"
)

// Scope is a permission a personal API key can carry (internal/keys). A
// browser session implicitly holds every scope; a key holds only its own,
// and only routes declared with web.Scope accept a key at all.
type Scope string

// Scopes. There are no board or admin scopes: a key cannot act as a
// session.
const (
	// ScopeLibraryWrite adds items to the owner's library.
	ScopeLibraryWrite Scope = "library:write"
	// ScopeLibraryRead lists the owner's library.
	ScopeLibraryRead Scope = "library:read"
)

// AllScopes lists every scope in display order.
var AllScopes = []Scope{ScopeLibraryWrite, ScopeLibraryRead}

// Valid reports whether s is a known scope.
func (s Scope) Valid() bool { return slices.Contains(AllScopes, s) }

// ViaKey reports whether the principal authenticated with an API key
// (Authorization: Bearer loom_…) rather than a browser session. Nil is not.
func (p *Principal) ViaKey() bool { return p != nil && p.KeyID != "" }

// Can reports whether the principal holds scope s: a session holds every
// valid scope, a key only those it was given. Nil can do nothing.
func (p *Principal) Can(s Scope) bool {
	if p == nil || !s.Valid() {
		return false
	}
	if !p.ViaKey() {
		return true
	}
	return slices.Contains(p.Scopes, s)
}

// BearerVerifier checks an API key from an Authorization: Bearer header.
// internal/keys implements it. It returns the key's principal, or an error:
// ErrInvalidCredentials for anything that is not a live key of an active
// user (the web layer answers 401 and never falls back to cookies), or a
// *RateLimitError.
type BearerVerifier interface {
	VerifyBearer(r *http.Request, token string) (*Principal, error)
}

// ErrInvalidCredentials means a bearer token was presented but is not a
// live key. Every reason (malformed, unknown, revoked, expired, disabled
// owner) gives the same error, so the answer reveals nothing.
var ErrInvalidCredentials = errors.New("invalid credentials")

// RateLimitError means the key, or the client address after too many bad
// tokens, is over its budget. Wait is how long until the next try.
type RateLimitError struct {
	Wait time.Duration
	// BadTokens: the per-address limit on invalid tokens, not the key's own.
	BadTokens bool
}

func (e *RateLimitError) Error() string { return "rate limited" }
