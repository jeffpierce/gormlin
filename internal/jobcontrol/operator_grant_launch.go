package jobcontrol

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) refuseLaunchGrant(e *execution, err error) {
	// Only host-typed messages are safe to copy into an operator-facing job row.
	message := "The operator’s permission could not be checked. The command was not started."
	var typed seam.TypedError
	var pointer *seam.TypedError
	if errors.As(err, &pointer) && pointer != nil {
		typed = *pointer
	} else {
		_ = errors.As(err, &typed)
	}
	if typed.Message != "" {
		message = typed.Message
	}
	a.Logger.Info("command job not started", "receipt", true, "job_id", e.job.JobID,
		"job_attempt_id", e.job.JobAttemptID, "operation_id", e.job.Producer.OperationID,
		"reason", seam.JobOperatorGrantRefusedBeforeLaunch, "cause_code", errorCode(err),
		"cause_type", typed.UnderlyingCause.Type, "effect", "no process created")
	a.noProcess(e, seam.JobOperatorGrantRefusedBeforeLaunch, errors.New(message))
}
