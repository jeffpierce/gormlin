package dag

import (
	"context"
	"database/sql"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func retryInvocationSettledTx(ctx context.Context, tx *ledger.WriteTx, observation seam.ChildResultObservation, selected *conversation.QualifiedWorkInvocation) error {
	if selected == nil {
		return nil // Qualified never-admitted decisions/stops have no provider invocation.
	}
	i := selected.Invocation
	if i.Active {
		return held("retry_active", "The prior invocation is active or its effect is unresolved")
	}
	if observation.Source.Kind == "recovery_retirement" {
		var settled int
		err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM provider_attempts WHERE operation_id=? AND state='abandoned_terminal'`, i.Accepted.OperationID).Scan(&settled)
		if err != nil {
			return err
		}
		if settled != 1 || i.State != "abandoned_terminal" {
			return held("retry_active", "The recovered invocation has not durably released its exact dispatch")
		}
		return nil
	}
	if i.State != "completed" && i.State != "failed" && i.State != "cancelled" {
		return held("retry_active", "The prior invocation is active or its effect is unresolved")
	}
	if observation.Source.Kind == "operator_work_stop" {
		// C6 requalified the exact durable origin-stop fence. A completed
		// handoff is only a closeout; cancelling its remaining work is distinct.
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

func nativeAbandonRetrySettledTx(ctx context.Context, tx *ledger.WriteTx, selected *conversation.QualifiedWorkInvocation) error {
	if selected == nil {
		return held("native_retry_missing", "The abandoned native dispatch or provider attempt is unavailable.")
	}
	i := selected.Invocation
	var attempt string
	err := tx.QueryRow(ctx, `SELECT state FROM provider_attempts WHERE operation_id=?`, i.Accepted.OperationID).Scan(&attempt)
	if err == sql.ErrNoRows {
		return held("native_retry_missing", "The abandoned native dispatch or provider attempt is unavailable.")
	}
	if err != nil {
		return err
	}
	if i.Active || i.State != "abandoned_unknown" || attempt != "abandoned_unknown" {
		return held("native_retry_active", "The selected native dispatch is not durably abandoned with unknown outcome.")
	}
	var receipts int
	if err = tx.QueryRow(ctx, `SELECT COUNT(*) FROM receipts WHERE operation_id=?`, i.Accepted.OperationID).Scan(&receipts); err != nil {
		return err
	}
	if receipts != 0 {
		return held("native_retry_terminal_receipt", "The abandoned native operation already has a provider receipt.")
	}
	return nil
}
