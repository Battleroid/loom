// Package auth defines who a request acts as (Principal) and the interface
// the web layer uses to authenticate requests. Sessions, passwords and OIDC
// are implemented by the accounts package; board roles by internal/access.
package auth

import (
	"context"
	"net/http"
)

// Role is a user's site role.
type Role string

// Site roles.
const (
	RoleUser  Role = "user"
	RoleAdmin Role = "admin"
)

// Principal is the signed-in user of a request (a browser session). An
// anonymous view-link visitor (M1) has no Principal; internal/access takes
// their link separately.
type Principal struct {
	UserID    string
	Username  string
	Role      Role
	SessionID string // hex of the stored session hash; safe to show and post back

	// MustChangePassword: the account still has the temporary password an
	// admin gave it. Until it is changed, pages redirect to /password and
	// APIs answer 403 (web.Router).
	MustChangePassword bool

	// MustEnrollMFA: LOOM_REQUIRE_MFA covers this password session's user
	// and they have no second factor yet. Until they set one up, pages
	// redirect to the two-factor settings and other APIs answer 403
	// (web.Router), after any temporary password is changed.
	MustEnrollMFA bool

	// KeyID is set (the key's id) when the request authenticated with a
	// personal API key; empty for browser sessions. A key principal has
	// the owner's UserID and Username, RoleUser whatever the owner's role,
	// no SessionID, and only its Scopes (see Can). The router lets it reach
	// only routes declared with web.Scope.
	KeyID  string
	Scopes []Scope
}

// IsAdmin reports whether the principal is a site admin. Nil is not, and
// neither is an API key, whoever owns it.
func (p *Principal) IsAdmin() bool { return p != nil && !p.ViaKey() && p.Role == RoleAdmin }

type ctxKey struct{}

// WithPrincipal returns ctx carrying p.
func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

// FromContext returns the request's principal, or nil for anonymous requests.
func FromContext(ctx context.Context) *Principal {
	p, _ := ctx.Value(ctxKey{}).(*Principal)
	return p
}

// Authenticator resolves a request's principal from its session cookie. It
// returns nil for anonymous requests (no cookie, or one that is stale).
type Authenticator interface {
	Authenticate(r *http.Request) (*Principal, error)
}

// Anonymous treats every request as anonymous.
type Anonymous struct{}

// Authenticate implements Authenticator.
func (Anonymous) Authenticate(*http.Request) (*Principal, error) { return nil, nil }
