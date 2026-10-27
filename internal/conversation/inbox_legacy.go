package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// AdoptLegacyInbox is a no-op: there is no durable legacy queue to adopt.
// Pending input is process state and ends with the process.
func (s *Store) AdoptLegacyInbox(_ context.Context, endpoint seam.SurfaceEndpoint) error {
	s.log.Debug("conversation.inbox.legacy_adopt_skipped", "module", "conversation", "principal_id", endpoint.PrincipalID, "reason", "no_durable_queue")
	return nil
}
