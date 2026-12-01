package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadJobResultParentOperationStatus uses the exact accepted operation's
// terminal result or active dispatch reservation; otherwise it stays unreadable.
func (s *Store) ReadJobResultParentOperationStatus(ctx context.Context, operation seam.OpaqueID) (seam.JobResultParentStatus, error) {
	if operation == "" {
		return seam.JobResultParentStatus{State: seam.JobResultParentUnreadable, Cause: "parent_operation_missing"}, nil
	}
	if err := ctx.Err(); err != nil {
		return seam.JobResultParentStatus{State: seam.JobResultParentUnreadable, Cause: "parent_operation_lookup_cancelled"}, err
	}
	state, terminalAt, known, err := joinOperationState(ctx, operation)
	if err != nil {
		return seam.JobResultParentStatus{State: seam.JobResultParentUnreadable, Cause: "parent_operation_lookup_failed"}, err
	}
	if known && terminalAt != nil && terminalOutcome(state) {
		return seam.JobResultParentStatus{State: seam.JobResultParentEnded, EvidenceSource: "operation_terminal_result"}, nil
	}
	if intent, found := dispatchIntentFor(string(operation)); found && intent.Active {
		return seam.JobResultParentStatus{State: seam.JobResultParentActive, EvidenceSource: "active_dispatch_intent"}, nil
	}
	return seam.JobResultParentStatus{State: seam.JobResultParentUnreadable, Cause: "parent_operation_liveness_unproven"}, nil
}
