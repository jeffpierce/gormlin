package dag

import "github.com/jeffpierce/gormlin/internal/seam"

// directDispatchStalled: the attempt was admitted but its child never ran
// (see dispatch_stall.go). A retry replaces it without proof of an outcome
// (there is no result to qualify), only that no turn of the child is active.
const directDispatchStalled = "dispatch_stalled"

// retryUndispatchedSource is eligible for a queued Retry that first stops
// the old origin. The replacement cannot start until that source settles.
func (s *Store) retryUndispatchedSource(run *runDoc, task *taskDoc, attempt *attemptDoc) bool {
	return attempt.WorkOriginID != "" && attempt.OperationID == "" && !attempt.CancelRequested &&
		!terminalAttempt(attempt.State) && !heldWithoutWork(run, attempt) && s.attemptStalled(run, task, attempt)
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
