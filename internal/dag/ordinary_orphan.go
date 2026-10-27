package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func ordinaryRetryFields(cmd seam.DAGTaskCommand) bool {
	return cmd.OrphanReleaseReceiptID != ""
}

func unknownRetryFields(cmd seam.DAGTaskCommand) bool {
	return cmd.AcknowledgeUnknownOutcome || cmd.NativeAbandonReceiptID != "" || cmd.OrphanReleaseReceiptID != "" || cmd.ExpectedSourceOperationID != ""
}

func validateOrdinaryRetryShape(cmd seam.DAGTaskCommand) error {
	if cmd.OrphanReleaseReceiptID != "" && !validHoldID(cmd.OrphanReleaseReceiptID) {
		return invalid("ordinary_retry_identity", "The ordinary owner-release receipt identity is invalid.")
	}
	if !ordinaryRetryFields(cmd) {
		return nil
	}
	if cmd.NativeAbandonReceiptID != "" || cmd.Recovery != nil || cmd.Action != "retry" || !cmd.AcknowledgeUnknownOutcome || cmd.ExpectedSourceOperationID == "" {
		return invalid("ordinary_retry_shape", "Ordinary owner-loss retry requires retry action, exact source operation and explicit acknowledgement without native recovery fields.")
	}
	if !validHoldID(cmd.ExpectedSourceOperationID) {
		return invalid("ordinary_retry_identity", "The ordinary source operation identity is invalid.")
	}
	return nil
}

func (s *Store) qualifyOrdinaryRetry(ctx context.Context, run *runDoc, cmd seam.DAGTaskCommand, origin string, observation seam.ChildResultObservation, selected *conversation.QualifiedWorkInvocation) error {
	if observation.Source.Kind != "ordinary_local_abandon" || observation.Outcome != seam.OutcomeUncertain {
		return held("retry_source", "Ordinary owner-loss retry requires the retained uncertain ordinary source.")
	}
	if observation.ChildWorkOriginID != seam.OpaqueID(origin) || observation.Source.ReceiptID != cmd.OrphanReleaseReceiptID || observation.Source.OperationID != cmd.ExpectedSourceOperationID {
		return conflict("ordinary_retry_source", "The ordinary owner-release receipt does not match the selected DAG attempt.")
	}
	if err := s.ordinaryRetrySettled(ctx, selected); err != nil {
		return err
	}
	if !retainedUncertain(run, cmd.ExpectedAttemptID, observation, "ordinary_local_abandon", cmd.ExpectedSourceOperationID, cmd.OrphanReleaseReceiptID) {
		return held("ordinary_retry_not_reconciled", "The unknown ordinary owner-loss result is still being retained in Jobs. Refresh before retrying.")
	}
	for _, t := range run.Tasks {
		for _, a := range t.Attempts {
			if a.OrdinaryRetry != nil && a.OrdinaryRetry.OrphanReleaseReceiptID == cmd.OrphanReleaseReceiptID {
				return conflict("ordinary_retry_used", "This ordinary owner-release receipt already has an explicit retry child.")
			}
		}
	}
	return nil
}

func ordinaryRetryReceipt(cmd seam.DAGTaskCommand) *seam.DAGOrdinaryOrphanRetryReceipt {
	if !ordinaryRetryFields(cmd) {
		return nil
	}
	return &seam.DAGOrdinaryOrphanRetryReceipt{SourceAttemptID: cmd.ExpectedAttemptID, SourceOperationID: cmd.ExpectedSourceOperationID, OrphanReleaseReceiptID: cmd.OrphanReleaseReceiptID, AcknowledgeUnknownOutcome: true}
}

func (s *Store) ordinaryRetrySettled(ctx context.Context, selected *conversation.QualifiedWorkInvocation) error {
	if selected == nil {
		return held("ordinary_retry_missing", "The abandoned ordinary dispatch is unavailable.")
	}
	i := selected.Invocation
	operation, conversationID := i.Accepted.OperationID, i.Accepted.ConversationID
	if i.Active || i.State != "abandoned_unknown" {
		return held("ordinary_retry_active", "The selected ordinary dispatch is not durably abandoned with unknown outcome.")
	}
	competing, err := s.joinOtherActiveDispatch(ctx, conversationID, operation)
	if err != nil {
		return err
	}
	if competing {
		return held("ordinary_retry_competing_dispatch", "The selected child conversation has another active dispatch; retry remains held until that dispatch settles.")
	}
	receipt, err := s.joinOperationHasReceipt(ctx, operation)
	if err != nil {
		return err
	}
	if receipt {
		return held("ordinary_retry_terminal_receipt", "The abandoned ordinary operation has a provider receipt and must be reconciled first.")
	}
	return nil
}
