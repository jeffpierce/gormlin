package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// reconcileRolloverSource settles the rollover's source operation when it is
// still marked active but the host no longer runs it.
func (s *Store) reconcileRolloverSource(ctx context.Context, commandID seam.OpaqueID) error {
	view, err := readContextRollover(ctx, commandID)
	if err != nil {
		return nil // no intent: the commit reports it
	}
	if view.Phase != "handoff_ready" || view.SourceOperationID == "" {
		return nil
	}
	facts, err := readDispatchFacts(ctx, view.SourceOperationID)
	if err != nil {
		return err
	}
	if !facts.Found || !facts.Active {
		return nil
	}
	_, origin, err := readAcceptedDispatch(ctx, view.SourceOperationID)
	if err != nil {
		return err
	}
	s.log.Info("conversation.context_rollover.source_reconcile", "module", "conversation", "command_id", commandID,
		"source_operation_id", view.SourceOperationID, "work_origin", origin.Work != nil)
	if origin.Work != nil {
		return s.healWorkOriginDispatch(ctx, string(view.SourceOperationID))
	}
	_, err = s.healActiveDispatch(ctx, string(view.SourceOperationID))
	return err
}

// healWorkOriginDispatch uses the same host activity probe as GUI dispatches,
// while retaining the operation's accepted Work provenance instead of
// inventing a SurfaceEndpoint.
func (s *Store) healWorkOriginDispatch(ctx context.Context, operationID string) error {
	if s.dispatchActivityReader == nil {
		return interruptedRetryError{Cause: "dispatch_activity_unavailable"}
	}
	active, err := s.dispatchActivityReader.IsOperationActive(ctx, seam.OpaqueID(operationID))
	if err != nil {
		return interruptedRetryError{Cause: "dispatch_activity_failed", Err: err}
	}
	if active {
		return nil
	}
	if err = settleInactiveWorkOperation(ctx, s, operationID); err != nil {
		return interruptedRetryError{Cause: "settlement_write_failed", Err: err}
	}
	s.log.Info("conversation.dispatch.interrupted_settled", "module", "conversation", "receipt", true, "operation_id", operationID,
		"cause_type", "dispatch_not_in_flight", "source_kind", "work")
	return nil
}
