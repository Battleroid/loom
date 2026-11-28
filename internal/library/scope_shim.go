package library

import (
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/web"
)

// TODO(api-keys): until bearer keys land, these stand in for
// web.Scope(auth.ScopeLibraryWrite), web.Scope(auth.ScopeLibraryRead) and
// (*auth.Principal).ViaKey. Swap them on the rebase.

func scopeWrite() web.RouteOpt { return func(*web.Route) {} }
func scopeRead() web.RouteOpt  { return func(*web.Route) {} }

func viaKey(*auth.Principal) bool { return false }
