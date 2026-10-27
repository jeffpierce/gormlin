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
	if observation.Source.Kind != "native_local_abandon" || observation.Outcome != seam.OutcomeUncertain {
		return held("retry_source", "Native abandonment retry requires the retained uncertain native source.")
	}
	if observation.ChildWorkOriginID != seam.OpaqueID(origin) || observation.Source.ReceiptID != cmd.NativeAbandonReceiptID || observation.Source.OperationID != cmd.ExpectedSourceOperationID {
		return conflict("native_retry_source", "The native abandonment receipt does not match the selected DAG attempt.")
	}
	if err := s.nativeAbandonRetrySettled(ctx, selected); err != nil {
		return err
	}
	if !retainedUncertain(run, cmd.ExpectedAttemptID, observation, "native_local_abandon", cmd.ExpectedSourceOperationID, cmd.NativeAbandonReceiptID) {
		return held("native_retry_not_reconciled", "The unknown native result is still being retained in Jobs. Refresh before retrying.")
	}
	for _, t := range run.Tasks {
		for _, a := range t.Attempts {
			if a.NativeRetry != nil && a.NativeRetry.AbandonReceiptID == cmd.NativeAbandonReceiptID {
				return conflict("native_retry_used", "This native abandonment receipt already has an explicit retry child.")
			}
		}
	}
	return nil
}

// retainedUncertain reports whether the attempt retains exactly this uncertain
// result with this source kind, operation and receipt.
func retainedUncertain(run *runDoc, attemptID seam.OpaqueID, obs seam.ChildResultObservation, kind string, operation, receipt seam.OpaqueID) bool {
	_, a := run.attempt(attemptID)
	if a == nil {
		return false
	}
	for _, r := range a.Results {
		if r.ResultID == obs.ResultID && r.ReceiptID == obs.ReceiptID && r.Outcome == string(seam.OutcomeUncertain) &&
			r.Source.Kind == kind && r.Source.OperationID == operation && r.Source.ReceiptID == receipt {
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

func validRecoveryReceipt(inv seam.WorkerRecoveryInvocation, commandID, runID seam.OpaqueID, taskID seam.OpaqueID, link *seam.DAGNativeAbandonRetryReceipt) bool {
	if inv.Call.Name != "worker_recovery" || inv.Call.ID == "" || inv.Actor.ToolCallID == "" || string(inv.Call.ID) != inv.Actor.ToolCallID || seam.WorkerRecoveryCommandID(inv) != commandID {
		return false
	}
	req, err := seam.DecodeWorkerRecoveryRequest(inv.Call.Arguments)
	return err == nil && req.Action == "retry_native" && req.OperationID == link.SourceOperationID && req.RunID == runID && req.TaskID == taskID && req.ExpectedAttemptID == link.SourceAttemptID && req.NativeAbandonReceiptID == link.AbandonReceiptID && req.AcknowledgeUnknownOutcome != nil && *req.AcknowledgeUnknownOutcome
}
