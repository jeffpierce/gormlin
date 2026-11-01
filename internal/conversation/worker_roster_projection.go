package conversation

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func projectRosterPreAdmissionStop(row *seam.WorkerRosterRow, stop *seam.ChildStopReceipt) {
	if stop == nil {
		return
	}
	row.State = seam.WorkerRosterCancelled
	row.Reason = "retained_pre_admission_stop"
	finished := stop.CreatedAt
	row.FinishedAt = &finished
}

func projectRosterOperatorStop(row *seam.WorkerRosterRow, result *seam.Result, stop *seam.WorkOperatorStopReceipt, rolloverCommand seam.OpaqueID, missingParent bool) {
	if stop == nil {
		if missingParent {
			row.Reason = "producer_resource_missing"
		}
		return
	}
	if result != nil {
		if result.Outcome == seam.OutcomeCompleted && rolloverCommand != "" {
			row.State = seam.WorkerRosterCancelled
			row.Reason = "operator_stopped_rollover_gap"
			finished := stop.CreatedAt
			row.FinishedAt = &finished
			return
		}
		row.Reason = "retained_terminal_receipt"
		return
	}
	row.Reason = "operator_stop_requested"
	if row.State != seam.WorkerRosterUnavailable {
		row.State = seam.WorkerRosterCancelling
	}
}

func projectRosterTerminal(row *seam.WorkerRosterRow, result *seam.Result, finishedAt *time.Time) {
	row.FinishedAt = finishedAt
	row.State = rosterOutcome(result.Outcome)
	row.Reason = "retained_terminal_receipt"
	row.Error = result.Error
}
