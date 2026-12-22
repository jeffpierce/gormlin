package exec

import (
	"fmt"
	"regexp"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// Cause type values for an exec call's unit event (tools.Failure).
const (
	causeJobTimeout     = "job_execution_deadline"
	causeJobCancelled   = "job_cancelled"
	causeJobInterrupted = "job_interrupted"
	causeJobUnsettled   = "job_not_settled"
	causeJobUnconfirmed = "external_outcome_unconfirmed"
)

var reasonPattern = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)

// foregroundFailure is what a foreground Jobs observation says about the
// call's end, for its unit event: the model reads the same facts in the
// result body. A stop, an interruption or the execution deadline is not a
// routine command failure, and a job whose far-side effect Jobs could not
// confirm has an unknown effect whatever its exit status. Nil means the
// call's IsError says it all (success, or a command that failed on its own).
func foregroundFailure(observation seam.JobForegroundResult) *tools.Failure {
	if observation.Waiter.State == seam.JobWaiterTransferred {
		return nil // moved to the background: this call admitted a job
	}
	job := observation.Status.Job
	reason := job.ReasonCode
	fence := observation.Waiter.FenceReason
	if reason == "" {
		reason = fence
	}
	detail := "job " + string(job.State)
	if job.Outcome != "" {
		detail = "job " + string(job.Outcome)
	}
	if reasonPattern.MatchString(reason) {
		detail += ": " + reason
	}
	failure := func(kind tools.FailureKind, code seam.Code, typ string) *tools.Failure {
		return &tools.Failure{Kind: kind, Effect: seam.EffectUnknown,
			Cause: seam.Cause{Code: code, Source: "tool.exec", Type: typ, Detail: detail}}
	}
	switch {
	case fence == seam.JobFenceExecutionDeadline:
		return failure(tools.FailureTimeout, codeToolTimeout, causeJobTimeout)
	case job.State != seam.JobTerminal:
		// The foreground wait ended before the job settled.
		if fence == seam.JobFenceParentCancelled {
			return failure(tools.FailureCancelled, codeToolCancelled, causeJobCancelled)
		}
		return failure(tools.FailureHost, "", causeJobUnsettled)
	case job.Outcome == seam.JobCancelled:
		return failure(tools.FailureCancelled, codeToolCancelled, causeJobCancelled)
	case reason == seam.CauseProjectReadUnavailable:
		return &tools.Failure{Kind: tools.FailureRefused, Effect: seam.EffectNone,
			Cause: seam.Cause{Code: seam.CodeProjectReadBoundaryUnavailable, Source: "tool.exec", Type: seam.CauseProjectReadUnavailable, Detail: job.Cause}}
	case reason == seam.JobOperatorGrantRefusedBeforeLaunch:
		return &tools.Failure{Kind: tools.FailureRefused, Effect: seam.EffectNone,
			Cause: seam.Cause{Code: "ERR-OPERATOR-GRANT-REVOKED", Source: "tool.exec", Type: reason, Detail: job.Cause}}
	case job.Outcome == seam.JobInterrupted:
		return failure(tools.FailureHost, "", causeJobInterrupted)
	case job.ExternalOutcomeUnconfirmed:
		kind := tools.FailureTool // the command settled; only its far side is unconfirmed
		return &tools.Failure{Kind: kind, Effect: seam.EffectUnknown,
			Cause: seam.Cause{Source: "tool.exec", Type: causeJobUnconfirmed, Detail: detail}}
	}
	return nil
}

// runFailure is the direct (non-Jobs) run's stop or timeout, for the unit
// event. A command that exited nonzero on its own stays a routine tool error.
func runFailure(result Result) *tools.Failure {
	switch result.ErrorCode {
	case codeToolTimeout:
		return &tools.Failure{Kind: tools.FailureTimeout, Effect: seam.EffectUnknown,
			Cause: seam.Cause{Code: codeToolTimeout, Source: "tool.exec", Type: "foreground_timeout", Detail: result.Error}}
	case codeToolCancelled:
		return &tools.Failure{Kind: tools.FailureCancelled, Effect: seam.EffectUnknown,
			Cause: seam.Cause{Code: codeToolCancelled, Source: "tool.exec", Type: "context_cancelled", Detail: result.Error}}
	}
	return nil
}

// exitStatusCause words a nonzero root exit. A status in the Windows NTSTATUS
// range (a crash or kill by the system) is also given in hex.
func exitStatusCause(code int64) string {
	if code >= 0xC0000000 && code <= 0xFFFFFFFF {
		return fmt.Sprintf("command exited with status %d (0x%X), terminated abnormally by the system", code, code)
	}
	return fmt.Sprintf("command exited with status %d", code)
}
