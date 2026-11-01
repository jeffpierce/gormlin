package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// AdoptLegacyInbox is the boot-time restore of the durable inbox: it puts back
// every operator-queued and Discord-admitted item that no committed message or
// admission claimed (inbox_durable_restore.go). It runs before the pending
// owners are listed and does its work once per process.
func (s *Store) AdoptLegacyInbox(ctx context.Context, _ seam.SurfaceEndpoint) error {
	return s.RestoreDurableInbox(ctx)
}
