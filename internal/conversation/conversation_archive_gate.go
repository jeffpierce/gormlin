package conversation

import (
	"context"
	"fmt"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// lockArchiveInbox orders the final direct-inbox observation and destructive
// mutation. Its caller holds hub.action and the target choice shard, and has
// already completed injected Jobs/DAG/agent preflight outside the lease.
// Other work producers do not yet share this gate.
func (s *Store) lockArchiveInbox(ctx context.Context, id seam.OpaqueID, action string) (func(), error) {
	lineage, err := s.archiveWorkLineage(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("check %s work lineage: %w", action, err)
	}
	ids := make([]string, len(lineage))
	owners := make(map[seam.OpaqueID]bool, len(lineage))
	for i, owner := range lineage {
		ids[i] = string(owner)
		owners[owner] = true
	}
	lease, err := s.homes.ConversationLifecycle().Acquire(ctx, ids...)
	if err != nil {
		return nil, err
	}
	verified, err := s.archiveWorkLineage(ctx, id)
	if err != nil || !reflect.DeepEqual(lineage, verified) {
		lease.Release()
		if err != nil {
			return nil, fmt.Errorf("recheck %s work lineage: %w", action, err)
		}
		return nil, catalogError(seam.CodeCatalogStale, "archive_lineage_changed", "The conversation's work lineage changed. Refresh and try again.")
	}
	if rolloverSettlementPending(lineage...) {
		lease.Release()
		return nil, catalogError(seam.CodeConversationBusy, "archive_rollover_settlement", "A continued conversation is still being settled. Retry after its messages are resolved.")
	}
	f := s.flight()
	f.mu.Lock()
	busy := false
	for _, pending := range f.inboxSubmissions {
		if owners[pending.item.ConversationID] {
			busy = true
			break
		}
	}
	if !busy {
		for _, record := range f.inbox {
			if owners[record.item.ConversationID] && (record.start != nil || record.item.State == "pending" || record.item.State == "preparing") {
				busy = true
				break
			}
		}
	}
	f.mu.Unlock()
	if !busy {
		for _, owner := range lineage {
			busy, err = s.archiveUnclaimedInbox(ctx, owner)
			if err != nil || busy {
				break
			}
		}
	}
	if err != nil {
		lease.Release()
		return nil, fmt.Errorf("recheck retained inbox before %s: %w", action, err)
	}
	if busy {
		lease.Release()
		return nil, catalogError(seam.CodeConversationBusy, "archive_inbox_changed", "A message or result is awaiting resolution in this conversation's work lineage. Resolve it before continuing.")
	}
	if err := ctx.Err(); err != nil {
		lease.Release()
		return nil, err
	}
	return lease.Release, nil
}
