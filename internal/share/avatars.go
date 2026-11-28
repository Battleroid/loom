package share

import (
	"context"

	"github.com/Battleroid/loom/internal/avatars"
)

// withAvatars fills in each member's avatar URL ("" for none).
func (s *Store) withAvatars(ctx context.Context, ms []Member) []Member {
	ids := make([]string, len(ms))
	for i, m := range ms {
		ids[i] = m.ID
	}
	urls := avatars.URLs(ctx, s.db.R, ids)
	for i := range ms {
		ms[i].Avatar = urls[ms[i].ID]
	}
	return ms
}
