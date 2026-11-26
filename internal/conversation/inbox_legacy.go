package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// AdoptLegacyInbox restores pending and review-only items before the host
// activates the pending conversations.
func (s *Store) AdoptLegacyInbox(ctx context.Context, _ seam.SurfaceEndpoint) error {
	return s.RestoreDurableInbox(ctx)
}
