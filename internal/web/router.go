// Package web holds the HTTP plumbing shared by every feature: the router
// with per-route access rules, middleware (logging, security headers, CSRF,
// authentication, client address), static assets, templates and JSON
// helpers.
package web

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Battleroid/loom/internal/auth"
)

// Access is who may call a route.
type Access int

// Access levels.
const (
	accessUnset Access = iota
	// AccessPublic: anyone.
	AccessPublic
	// AccessUser: a signed-in session.
	AccessUser
	// AccessAdmin: a signed-in site admin.
	AccessAdmin
	// AccessBoard: a board route reachable by a session or (M1) a view-link
	// cookie. The router lets every request through; the handler must
	// resolve the caller's board role with internal/access and answer
	// Errors.Unauthenticated, 403 or 404 itself.
	AccessBoard
)

func (a Access) String() string {
	return [...]string{"unset", "public", "user", "admin", "board"}[a]
}

// Route describes one registered route.
type Route struct {
	Pattern string
	Access  Access
	// LargeBody exempts the route from the default request body limits
	// (MaxFormBody, BodyReadTimeout, no multipart); see body.go.
	LargeBody bool
	// Redact marks a route whose URL carries a token. Request logs carry
	// only route patterns, so nothing in a path or query is ever logged;
	// the mark keeps that intent visible next to the route.
	Redact bool
	// PasswordChange marks a route a session with a temporary password may
	// still use (the change-password page and its API, sign-out, assets).
	// Every other route sends such a session to the change page first.
	PasswordChange bool
	// MFASetup marks a route a session that must set up a second factor
	// (LOOM_REQUIRE_MFA) may still use: the settings page and the
	// enrolment APIs. PasswordChange routes are open to it too.
	MFASetup bool
	// Scope is the API key scope that also opens the route (web.Scope):
	// a session, or a bearer key holding it. Empty: no key may call it.
	Scope auth.Scope
}

// RouteOpt configures a route.
type RouteOpt func(*Route)

// Public allows anyone.
func Public() RouteOpt { return func(r *Route) { r.Access = AccessPublic } }

// SignedIn requires a browser session.
func SignedIn() RouteOpt { return func(r *Route) { r.Access = AccessUser } }

// Scope lets a personal API key that holds s call the route, as well as a
// session: Authorization: Bearer loom_… (internal/keys). It implies
// SignedIn and may be given with it, in either order; with Public, Admin
// or Board it panics at registration. Every route without a Scope refuses
// keys with 403, so a key never reaches a session or admin route.
func Scope(s auth.Scope) RouteOpt { return func(r *Route) { r.Scope = s } }

// Admin requires a site admin's session.
func Admin() RouteOpt { return func(r *Route) { r.Access = AccessAdmin } }

// Board marks a board route: a session or a view-link cookie, resolved by
// the handler through internal/access (see AccessBoard).
func Board() RouteOpt { return func(r *Route) { r.Access = AccessBoard } }

// Redact marks a route whose URL carries a token or secret.
func Redact() RouteOpt { return func(r *Route) { r.Redact = true } }

// PasswordChange lets a session that must change its temporary password
// use the route (see Route.PasswordChange).
func PasswordChange() RouteOpt { return func(r *Route) { r.PasswordChange = true } }

// PasswordPage is where a session with a temporary password is sent.
const PasswordPage = "/password"

// MFASetup lets a session that must set up a second factor use the route
// (see Route.MFASetup).
func MFASetup() RouteOpt { return func(r *Route) { r.MFASetup = true } }

// MFASetupPage is where a session that must set up a second factor is sent.
const MFASetupPage = "/settings#settings-2fa"

// mfaFirst answers a request from a session that must set up a second
// factor first: pages go to the settings section, the rest is 403.
func (rt *Router) mfaFirst(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodGet && !IsAPI(r) {
		http.Redirect(w, r, MFASetupPage, http.StatusSeeOther)
		return
	}
	rt.errors.Error(w, r, http.StatusForbidden, "Set up two-factor authentication first.")
}

// Router wraps http.ServeMux. Every route must declare its access.
type Router struct {
	mux    *http.ServeMux
	routes []Route
	csp    string
	errors *ErrorPages

	bodyTimeout time.Duration // BodyReadTimeout; shorter in tests
}

// NewRouter creates a router. csp is the Content-Security-Policy every
// response gets (NewCSP); errs renders error pages.
func NewRouter(csp string, errs *ErrorPages) *Router {
	return &Router{mux: http.NewServeMux(), csp: csp, errors: errs, bodyTimeout: BodyReadTimeout}
}

// Handle registers h for pattern (ServeMux syntax, e.g. "POST /api/projects").
func (rt *Router) Handle(pattern string, h http.Handler, opts ...RouteOpt) {
	route := Route{Pattern: pattern}
	for _, o := range opts {
		o(&route)
	}
	if route.Scope != "" {
		if !route.Scope.Valid() {
			panic(fmt.Sprintf("web: route %q has unknown scope %q", pattern, route.Scope))
		}
		if route.Access == accessUnset {
			route.Access = AccessUser
		}
		if route.Access != AccessUser {
			panic(fmt.Sprintf("web: route %q: Scope goes with SignedIn only, not %v", pattern, route.Access))
		}
	}
	if route.Access == accessUnset {
		panic(fmt.Sprintf("web: route %q must declare access (Public, SignedIn, Scope, Admin or Board)", pattern))
	}
	rt.routes = append(rt.routes, route)
	rt.mux.Handle(pattern, rt.wrap(route, h))
}

// HandleFunc registers f for pattern.
func (rt *Router) HandleFunc(pattern string, f http.HandlerFunc, opts ...RouteOpt) {
	rt.Handle(pattern, f, opts...)
}

// Routes lists registered routes (for tests that audit access rules).
func (rt *Router) Routes() []Route { return append([]Route(nil), rt.routes...) }

// Handler returns the mux with a 404 for everything unmatched. Call once,
// after all Handle calls.
func (rt *Router) Handler() http.Handler {
	rt.mux.Handle("/", rt.wrap(Route{Pattern: "/", Access: AccessPublic}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rt.errors.NotFound(w, r)
	})))
	return rt.mux
}

func (rt *Router) wrap(route Route, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if li := logInfoFrom(r.Context()); li != nil {
			li.pattern = route.Pattern
		}
		if rt.csp != "" {
			w.Header().Set("Content-Security-Policy", rt.csp)
		}
		if !rt.limitBody(route, w, r) {
			return
		}
		p := auth.FromContext(r.Context())
		// One gate for API keys, before any access level: a key reaches
		// only a Scope route, and only with that scope. It never falls
		// through to the Public, Board, SignedIn or Admin handling below.
		if p.ViaKey() {
			if route.Scope == "" {
				r = r.WithContext(auth.WithPrincipal(r.Context(), nil))
				rt.errors.Error(w, r, http.StatusForbidden, "API keys can't use this route.")
				return
			}
			if !p.Can(route.Scope) {
				r = r.WithContext(auth.WithPrincipal(r.Context(), nil))
				rt.errors.Error(w, r, http.StatusForbidden, "This key needs the "+string(route.Scope)+" scope.")
				return
			}
			h.ServeHTTP(w, r)
			return
		}
		if p != nil && p.MustChangePassword && !route.PasswordChange {
			rt.passwordFirst(w, r)
			return
		}
		if p != nil && p.MustEnrollMFA && !route.PasswordChange && !route.MFASetup {
			rt.mfaFirst(w, r)
			return
		}
		switch route.Access {
		case AccessPublic, AccessBoard:
		case AccessUser:
			if p == nil {
				rt.errors.Unauthenticated(w, r)
				return
			}
		case AccessAdmin:
			if p == nil {
				rt.errors.Unauthenticated(w, r)
				return
			}
			if !p.IsAdmin() {
				rt.errors.Error(w, r, http.StatusForbidden, "Admins only.")
				return
			}
		}
		h.ServeHTTP(w, r)
	})
}

// IsAPI reports whether r should get JSON errors: everything under /api/,
// API key (bearer) requests anywhere, and requests that ask for JSON only.
func IsAPI(r *http.Request) bool {
	if _, bearer := bearerToken(r); bearer || strings.HasPrefix(r.URL.Path, "/api/") {
		return true
	}
	accept := r.Header.Get("Accept")
	return strings.Contains(accept, "application/json") && !strings.Contains(accept, "text/html")
}

// passwordFirst answers a request from a session that still has its
// temporary password: pages (GET) go to the change page and come back,
// everything else is 403 (JSON under /api/).
func (rt *Router) passwordFirst(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodGet && !IsAPI(r) {
		http.Redirect(w, r, PasswordPage+"?next="+url.QueryEscape(SafeNext(r.URL.RequestURI())), http.StatusSeeOther)
		return
	}
	rt.errors.Error(w, r, http.StatusForbidden, "Change your temporary password first.")
}
