package jobs

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// finalizeSettlementActions publishes the action consequence in the same
// transaction as the terminal job record. A terminal job must not reopen with
// an admitted cancellation merely because the host stopped between commits.
func finalizeSettlementActions(ctx context.Context, tx *ledger.WriteTx, job seam.JobRecord) error {
	state, reason := seam.JobActionUncertain, "job_outcome_uncertain"
	switch job.Outcome {
	case seam.JobCancelled:
		state, reason = seam.JobActionStopped, "job_cancelled_group_stopped"
		if job.Process == nil {
			reason = "cancelled_before_creation"
		}
	case seam.JobSucceeded, seam.JobFailed:
		state, reason = seam.JobActionCompleted, "job_completed"
	}
	rows, err := tx.Query(ctx, `SELECT receipt_id,state_json,state FROM command_job_actions WHERE job_id=? AND job_attempt_id=? AND state IN (?,?)`,
		job.JobID, job.JobAttemptID, seam.JobActionAdmitted, seam.JobActionRequested)
	if err != nil {
		return safeDBError("read settlement actions", err)
	}
	defer rows.Close()
	updated := now()
	updatedAt := updated.UTC().Format(time.RFC3339Nano)
	for rows.Next() {
		var receiptID, raw string
		var durableState seam.JobActionState
		if err := rows.Scan(&receiptID, &raw, &durableState); err != nil {
			return safeDBError("scan settlement action", err)
		}
		var action seam.JobAction
		if err := decode(raw, &action); err != nil {
			return safeDBError("decode settlement action", err)
		}
		// The indexed state column is the bounded query projection. A final
		// JSON state indicates corruption rather than permission to rewrite it.
		if actionFinal(action.State) {
			return jobErr(seam.CodeJobInvalid, "settlement action projections disagree")
		}
		if action.State != durableState || !actionTransition(action.State, state) {
			return jobErr(seam.CodeJobInvalid, "settlement action state is invalid")
		}
		if action.Receipt.Action == detachAction {
			continue
		}
		action.State, action.ReasonCode = state, reason
		action.UpdatedAt = updated
		encoded, err := encode(action)
		if err != nil {
			return safeDBError("encode settlement action", err)
		}
		if _, err = tx.Exec(ctx, `UPDATE command_job_actions SET state_json=?,state=?,updated_at=? WHERE receipt_id=? AND state IN (?,?)`,
			encoded, state, updatedAt, receiptID, seam.JobActionAdmitted, seam.JobActionRequested); err != nil {
			return safeDBError("persist settlement action", err)
		}
	}
	if err = rows.Err(); err != nil {
		return safeDBError("read settlement actions", err)
	}
	return nil
}
