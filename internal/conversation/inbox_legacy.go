package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// AdoptLegacyInbox puts the inbox queue log's open items back (pending) before
// the host activates the pending conversations.
func (s *Store) AdoptLegacyInbox(ctx context.Context, _ seam.SurfaceEndpoint) error {
	return s.RestoreDurableInbox(ctx)
}
