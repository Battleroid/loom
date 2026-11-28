package web

import (
	"testing"

	"github.com/Battleroid/loom/internal/auth"
)

func TestScopeRouteOption(t *testing.T) {
	rt := NewRouter("", &ErrorPages{})
	rt.HandleFunc("GET /a", nil, Scope(auth.ScopeLibraryRead))
	rt.HandleFunc("GET /b", nil, SignedIn(), Scope(auth.ScopeLibraryWrite))
	rt.HandleFunc("GET /c", nil, Scope(auth.ScopeLibraryWrite), SignedIn())
	for _, r := range rt.Routes() {
		if r.Access != AccessUser || r.Scope == "" {
			t.Errorf("%s: %v %q", r.Pattern, r.Access, r.Scope)
		}
	}
	for name, opts := range map[string][]RouteOpt{
		"public":  {Public(), Scope(auth.ScopeLibraryRead)},
		"admin":   {Scope(auth.ScopeLibraryRead), Admin()},
		"board":   {Board(), Scope(auth.ScopeLibraryRead)},
		"unknown": {Scope("admin")},
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			rt.HandleFunc("GET /"+name, nil, opts...)
		}()
	}
}
