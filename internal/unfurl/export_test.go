package unfurl

import "github.com/Battleroid/loom/internal/ratelimit"

// SetLimit replaces the per-user fetch limiter (tests that unfurl a lot).
func (s *Service) SetLimit(l *ratelimit.Limiter) { s.d.Limit = l }
