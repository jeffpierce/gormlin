package conversation

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Caller holds flight.mu. Verify exact host-only fields as well as the public
// item; only the known preparing transition may differ from the snapshot. A
// rollover arming its fence does not end a claim already made: the fence only
// keeps new claims out.
func validateInboxClaimLocked(f *flightMemory, a *inboxClaimAttempt) error {
	if len(a.items) != len(a.original) || len(a.items) != len(a.snapshots) {
		return inboxClaimBatchChanged()
	}
	for i, id := range a.items {
		r := f.inbox[id]
		if r == nil || r.mutating || r.claim != a || r.item.ConversationID != a.conversation {
			return inboxClaimBatchChanged()
		}
		copy := *r
		if a.preparing {
			original := a.original[i]
			if r.item.State != "preparing" || r.item.OperationID != a.operation || r.item.Boundary != a.boundary || r.item.Sequence != a.sequence || r.item.Revision != original.Revision+1 {
				return inboxClaimBatchChanged()
			}
			copy.item.State, copy.item.OperationID, copy.item.Boundary, copy.item.Sequence, copy.item.Revision = original.State, original.OperationID, original.Boundary, original.Sequence, original.Revision
		}
		raw, err := json.Marshal(snapshotInboxRecord(&copy))
		if err != nil || !bytes.Equal(raw, a.snapshots[i]) {
			return inboxClaimBatchChanged()
		}
	}
	return nil
}

// Caller holds flight.mu on entry and on return. Other owners can inspect or
// stop unrelated work while this exact claim's disk operation is pending.
func inboxClaimIO(ctx context.Context, f *flightMemory, a *inboxClaimAttempt, write func() error) (err error) {
	a.ioBusy = true
	f.mu.Unlock()
	defer func() {
		panicValue := recover()
		f.mu.Lock()
		a.ioBusy = false
		if panicValue != nil {
			a.ioPanic = true
			// The caller owns a notification scope until after flight.mu is released.
			// Preserve the write panic even if queuing the invalidation itself panics.
			func() {
				defer func() { _ = recover() }()
				notifyStateContext(ctx, seam.StateTopicConversationInbox, string(a.conversation), 0)
			}()
			panic(panicValue)
		}
	}()
	return write()
}
