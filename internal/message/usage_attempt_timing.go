package message

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// usageAttemptSlow is where opening a usage attempt stops being routine and
// is logged at INFO; below it the line is DEBUG.
const usageAttemptSlow = 250 * time.Millisecond

// logUsageAttemptOpened times the step between the request's window evidence
// and the money-policy admission: capturing the parked request (the pending
// and the canonical request, whose history grows with the transcript) and
// opening the attempt. On 2026-12-08 10:28:02.808-04.748 PT it took 1.94 s
// with no line at all (gormlin_bugs:653).
func (a *Authority) logUsageAttemptOpened(job *dispatchJob, attemptID seam.OpaqueID, parked bool, canonicalEntries int,
	prepareTook, total time.Duration, err error) {
	log := a.logWith(job.op.operationID, job.op.traceID)
	level := log.Debug
	if total >= usageAttemptSlow {
		level = log.Info
	}
	outcome, cause := "opened", ""
	if err != nil {
		outcome, cause = "refused", typedCauseType(err)
	}
	level("message: usage attempt opened", "decision_point", "usage_admission", "attempt_id", attemptID,
		"policy_park", parked, "canonical_history_entries", canonicalEntries,
		"park_capture_ms", prepareTook.Milliseconds(), "open_ms", (total - prepareTook).Milliseconds(),
		"total_ms", total.Milliseconds(), "outcome", outcome, "cause_type", cause)
}
