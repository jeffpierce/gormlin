package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func nativeRetryFields(cmd seam.DAGTaskCommand) bool {
	return cmd.AcknowledgeUnknownOutcome || cmd.NativeAbandonReceiptID != "" || cmd.ExpectedSourceOperationID != ""
}

func validateNativeRetryShape(cmd seam.DAGTaskCommand) error {
	if cmd.OrphanReleaseReceiptID != "" {
		return nil
	}
	for _, id := range []seam.OpaqueID{cmd.NativeAbandonReceiptID, cmd.ExpectedSourceOperationID} {
		if id != "" && !validHoldID(id) {
			return invalid("native_retry_identity", "The native abandonment retry identity is invalid.")
		}
	}
	if !nativeRetryFields(cmd) {
		return nil
	}
	if cmd.Action != "retry" {
		return invalid("native_retry_action", "Native abandonment retry fields are only valid for retry.")
	}
	if !cmd.AcknowledgeUnknownOutcome || cmd.NativeAbandonReceiptID == "" || cmd.ExpectedSourceOperationID == "" {
		return invalid("native_retry_shape", "Native abandonment retry requires explicit acknowledgement and both exact source identities.")
	}
	return nil
}

func (s *Store) qualifyNativeRetry(ctx context.Context, run *runDoc, cmd seam.DAGTaskCommand, origin string, observation seam.ChildResultObservation, selected *conversation.QualifiedWorkInvocation) error {
	if observation.Source.Kind != "native_local_abandon" || observation.Outcome != seam.OutcomeInterrupted {
		return held("retry_source", "Native abandonment retry requires the retained uncertain native source.")
	}
	if observation.ChildWorkOriginID != seam.OpaqueID(origin) || observation.Source.OperationID != cmd.ExpectedSourceOperationID {
		return conflict("native_retry_source", "The native abandonment source does not match the selected DAG attempt.")
	}
	if err := s.nativeAbandonRetrySettled(ctx, selected); err != nil {
		return err
	}
	// The result is this process's own receipt: the run record may simply not
	// have caught up with it yet. The retry does not wait for that.
	if !retainedUncertain(run, cmd.ExpectedAttemptID, observation, "native_local_abandon", cmd.ExpectedSourceOperationID) {
		s.log.Info("DAG retry of an abandoned native worker proceeds before the run recorded its result", "module", "dag", "run_id", run.RunID, "task_id", cmd.TaskID,
			"attempt_id", cmd.ExpectedAttemptID, "result_id", observation.ResultID, "effect", "the retry starts a new attempt now without waiting for the run record")
	}
	return nil
}

// retainedUncertain reports whether the attempt retains exactly this uncertain
// result with this source kind and operation.
func retainedUncertain(run *runDoc, attemptID seam.OpaqueID, obs seam.ChildResultObservation, kind string, operation seam.OpaqueID) bool {
	_, a := run.attempt(attemptID)
	if a == nil {
		return false
	}
	for _, r := range a.Results {
		if r.ResultID == obs.ResultID && r.ReceiptID == obs.ReceiptID && r.Outcome == string(seam.OutcomeInterrupted) &&
			r.Source.Kind == kind && r.Source.OperationID == operation {
			return true
		}
	}
	return false
}

func nativeRetryReceipt(cmd seam.DAGTaskCommand) *seam.DAGNativeAbandonRetryReceipt {
	if cmd.OrphanReleaseReceiptID != "" || !nativeRetryFields(cmd) {
		return nil
	}
	return &seam.DAGNativeAbandonRetryReceipt{
		Recovery:        cmd.Recovery,
		SourceAttemptID: cmd.ExpectedAttemptID, SourceOperationID: cmd.ExpectedSourceOperationID,
		AbandonReceiptID: cmd.NativeAbandonReceiptID, AcknowledgeUnknownOutcome: true,
	}
}
