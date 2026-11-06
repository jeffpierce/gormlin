package message

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Stable step tokens for context-preparation exits that are not a known
// context-summary failure. The token is the receipt's cause and the typed
// failure's underlying cause type and reason.
const (
	prepStepLoadCheckpoint    = "load_checkpoint"
	prepStepProjectContext    = "project_context"
	prepStepPlanSource        = "plan_source"
	prepStepOutputReserve     = "output_reserve"
	prepStepSummarizeSource   = "summarize_source"
	prepStepSealRetainedSrc   = "seal_retained_source"
	prepStepCoverageMismatch  = "coverage_mismatch"
	prepStepProjectCheckpoint = "project_checkpoint"
	prepStepSaveCheckpoint    = "save_checkpoint"
	prepStepUnclassified      = "unclassified"
)

// contextPrepStepError names the preparation step that failed. Its message is
// the wrapped error's own text, which every wrapped step builds from counts,
// generations, identifiers and fixed wording; none carries transcript, tool
// result or page text.
type contextPrepStepError struct {
	step string
	err  error
}

func (e contextPrepStepError) Error() string { return e.err.Error() }
func (e contextPrepStepError) Unwrap() error { return e.err }

func prepStep(step string, err error) error {
	if err == nil {
		return nil
	}
	return contextPrepStepError{step: step, err: err}
}

func contextPrepStep(cause error) (contextPrepStepError, bool) {
	var step contextPrepStepError
	ok := errors.As(cause, &step)
	return step, ok
}

// logContextPreparationFailure records why the turn was not sent. A known
// context-summary failure is an expected outcome the operator already sees in
// chat, so it stays a receipt; any other failure is a defect and logs at ERROR.
func (a *Authority) logContextPreparationFailure(job *dispatchJob, typed seam.TypedError, cause error) {
	attrs := []any{"module", "message", "receipt", true,
		"operation_id", job.op.operationID, "conversation_id", job.cmd.ConversationID,
		"decision", "fail_context_preparation", "cause", typed.UnderlyingCause.Reason,
		"error", typed.UnderlyingCause.Message,
		"error_code", typed.Code, "usage_attempt_ids", job.usageAttemptIDs}
	if typed.Code == seam.CodeContextSummaryFailed {
		a.log.Info("message: context preparation failed", attrs...)
		return
	}
	a.log.Error("message: context preparation failed", append(attrs,
		"effect", "the turn was not sent; a DAG worker attempt fails")...)
}
