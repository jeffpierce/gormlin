package conversation

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// errLineageStillWriting says work began writing into the lineage between the
// wait and the lifecycle lease; the caller releases everything and waits again.
var errLineageStillWriting = errors.New("conversation work lineage began writing again")

// lockArchiveLineage takes the lifecycle lease of the conversation's work
// lineage as it is now and confirms, under the lease, that nothing is writing
// into it. Its caller holds hub.action and the target choice shard. A lineage
// that changed while the lease was taken is leased again as it now is.
// errLineageStillWriting returns the lease released, so the action waits for
// that work and then applies.
func (s *Store) lockArchiveLineage(ctx context.Context, id seam.OpaqueID, lineage []seam.OpaqueID, action string) (func(), error) {
	for {
		ids := make([]string, len(lineage))
		for i, owner := range lineage {
			ids[i] = string(owner)
		}
		lease, err := s.homes.ConversationLifecycle().Acquire(ctx, ids...)
		if err != nil {
			return nil, err
		}
		verified, err := s.archiveWorkLineage(ctx, id)
		if err != nil {
			lease.Release()
			return nil, fmt.Errorf("recheck %s work lineage: %w", action, err)
		}
		if !reflect.DeepEqual(lineage, verified) {
			lease.Release()
			s.log.Info("conversation: "+action+" leases the lineage as it is now", "module", "conversation",
				"conversation_id", id, "lineage_before", len(lineage), "lineage_now", len(verified),
				"decision", "lease_current_lineage", "cause", "lineage_changed_before_lease")
			lineage = verified
			continue
		}
		cause, err := s.lineageWriting(ctx, id, lineage)
		if err != nil {
			lease.Release()
			return nil, err
		}
		if cause != "" {
			lease.Release()
			s.log.Info("conversation: "+action+" waits again", "module", "conversation", "conversation_id", id,
				"decision", "wait_then_apply", "cause", cause)
			return nil, errLineageStillWriting
		}
		if err := ctx.Err(); err != nil {
			lease.Release()
			return nil, err
		}
		return lease.Release, nil
	}
}
