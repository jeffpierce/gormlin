package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// directDispatchStalled: the attempt was admitted but its child never ran, and
// the run holds it as dispatch_stalled. The retry needs no source proof (there
// is no result to qualify), only that no turn of the child is active.
const directDispatchStalled = "dispatch_stalled"

// qualifyStalledRetry accepts a retry of a stalled attempt from the person or
// the parent agent. The child's job file reads running from admission, so the
// retry looks only at its invocations: a turn that is active means the child
// did start after all and the retry is refused.
func (s *Store) qualifyStalledRetry(ctx context.Context, run *runDoc, cmd seam.DAGTaskCommand, origin seam.OpaqueID, g retryGrant) error {
	if !g.allowed {
		return held("retry_not_parent", "Only the agent that started this run, from its own conversation, or the person in Board or Jobs can start this task again.")
	}
	active, err := s.invocationActive(ctx, origin)
	if err != nil {
		return err
	}
	if active {
		return held("retry_attempt_live", "This task's attempt has started running. Retry it after that attempt ends.")
	}
	if descendantAttempts(run, cmd.TaskID) {
		return held("retry_descendant", "A descendant attempt already accepted this predecessor")
	}
	return nil
}

// stopStalledPredecessor orders the cancel of the stalled attempt's child when
// a retry replaces it, so the abandoned child cannot start later beside its
// replacement. The service drives it like any cancel; its result lands on the
// old attempt. It runs on the run copy of recordRetryReceipt.
func stopStalledPredecessor(r *runDoc, taskID, oldID seam.OpaqueID) {
	_, old := r.attempt(oldID)
	if old == nil || old.WorkOriginID == "" || old.CancelRequested {
		return
	}
	old.CancelRequested = true
	r.Cancels = append(r.Cancels, &cancelDoc{CommandID: seam.NewOpaqueID(), TaskID: taskID, AttemptID: oldID, WorkOriginID: old.WorkOriginID, CreatedAt: now()})
	r.appendLog("cancel_requested", string(taskID), string(oldID), "replaced_by_retry_after_dispatch_stalled", "")
}
