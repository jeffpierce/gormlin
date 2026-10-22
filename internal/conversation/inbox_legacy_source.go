package conversation

import (
	"context"
	"database/sql"
	"errors"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Old receipts predate presentation metadata. Recover it from the immutable
// producer/resource links; never rewrite the original admitted command/digest.
func legacyWakeInboxSourceTx(ctx context.Context, tx *ledger.WriteTx, wake seam.WakeAdmission, cmd *seam.WakeCreateCommand) error {
	if cmd.InboxOrigin != "" {
		return nil
	}
	switch wake.Producer.Kind {
	case "teams.delivery":
		cmd.InboxOrigin = "agent"
		cmd.InboxSourceRef = "Teams sender " + string(wake.Producer.PrincipalID) + " delivery " + string(wake.Producer.ResourceID)
	case "heartbeat.occurrence":
		var schedule string
		if err := tx.QueryRow(ctx, `SELECT schedule_id FROM heartbeat_occurrences WHERE occurrence_id=? AND wake_origin_id=?`, wake.Producer.ResourceID, wake.WorkOriginID).Scan(&schedule); err != nil {
			return err
		}
		cmd.InboxOrigin = "wake"
		cmd.InboxSourceRef = "heartbeat schedule " + schedule + " occurrence " + string(wake.Producer.ResourceID)
	case "review.feedback":
		cmd.InboxOrigin = "operator"
		cmd.InboxSourceRef = "review feedback"
	default:
		var resultID string
		jobErr := tx.QueryRow(ctx, `SELECT result_id FROM job_result_publications WHERE wake_origin_id=?`, wake.WorkOriginID).Scan(&resultID)
		if jobErr == nil {
			var job string
			if err := tx.QueryRow(ctx, `SELECT job_id FROM command_job_result_outbox WHERE result_id=?`, resultID).Scan(&job); err != nil {
				return err
			}
			cmd.InboxOrigin = "job"
			cmd.InboxSourceRef = "job " + job
			return nil
		}
		if !errors.Is(jobErr, sql.ErrNoRows) {
			return jobErr
		}

		// A child-result publication retains its exact result link independently
		// of the spawning producer's kind (tool.child, DAG, or another host).
		var result string
		err := tx.QueryRow(ctx, `SELECT result_id FROM child_result_deliveries WHERE wake_origin_id=?`, wake.WorkOriginID).Scan(&result)
		if err == nil {
			cmd.InboxOrigin = "agent"
			cmd.InboxSourceRef = "child result " + result
		}
		// No publication row simply means a generic wake, not missing source data.
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	return nil
}
