package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) retryInvocationSettled(ctx context.Context, observation seam.ChildResultObservation, selected *conversation.QualifiedWorkInvocation) error {
	if selected == nil {
		return nil // Qualified never-admitted decisions/stops have no provider invocation.
	}
	i := selected.Invocation
	if i.Active {
		return held("retry_active", "The prior invocation is active or its effect is unresolved")
	}
	if observation.Source.Kind == "recovery_retirement" {
		state, found, err := s.joinProviderAttemptState(ctx, i.Accepted.OperationID)
		if err != nil {
			return err
		}
		if !found || state != "abandoned_terminal" || i.State != "abandoned_terminal" {
			return held("retry_active", "The recovered invocation has not released its exact dispatch")
		}
		return nil
	}
	if i.State != "completed" && i.State != "failed" && i.State != "cancelled" {
		return held("retry_active", "The prior invocation is active or its effect is unresolved")
	}
	if observation.Source.Kind == "operator_work_stop" {
		// A completed handoff is only a closeout; cancelling its remaining work
		// is distinct.
		if i.State == "completed" && (selected.Rollover == nil || i.Result == nil || i.Result.Outcome != seam.OutcomeCompleted) {
			return held("retry_source", "The completed invocation has no remaining stopped handoff work to retry.")
		}
		return nil
	}
	if i.Result == nil || (i.Result.Outcome != seam.OutcomeFailed && i.Result.Outcome != seam.OutcomeCancelled) || i.Result.Outcome != observation.Outcome {
		return held("retry_active", "The prior invocation has no matching failed or cancelled terminal result")
	}
	return nil
}

func (s *Store) nativeAbandonRetrySettled(ctx context.Context, selected *conversation.QualifiedWorkInvocation) error {
	if selected == nil {
		return held("native_retry_missing", "The abandoned native dispatch or provider attempt is unavailable.")
	}
	i := selected.Invocation
	state, found, err := s.joinProviderAttemptState(ctx, i.Accepted.OperationID)
	if err != nil {
		return err
	}
	if !found {
		return held("native_retry_missing", "The abandoned native dispatch or provider attempt is unavailable.")
	}
	if i.Active || i.State != "abandoned_unknown" || state != "abandoned_unknown" {
		return held("native_retry_active", "The selected native dispatch is not durably abandoned with unknown outcome.")
	}
	receipt, err := s.joinOperationHasReceipt(ctx, i.Accepted.OperationID)
	if err != nil {
		return err
	}
	if receipt {
		return held("native_retry_terminal_receipt", "The abandoned native operation already has a provider receipt.")
	}
	return nil
}
