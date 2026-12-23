package dag

import (
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// What a new attempt is told about the review so far. All of it is read from
// the saved verdicts and rulings, so an attempt that replaces one the provider
// cut off is told the same as the one before it.

// rejectionNote tells a reviewed task's next worker why the reviewer rejected
// the result. It is empty when the newest verdict on the task is no rejection.
func rejectionNote(run *runDoc, t *taskDoc) string {
	v, judged := newestRejection(run, t)
	if v == nil {
		return ""
	}
	return fmt.Sprintf("A reviewer rejected attempt %d of this task. Their reasons:\n%s\nAddress them in this attempt.", judged.Ordinal, v.Reasons)
}

// rulingForWorker is the text of the retry_at that ordered this attempt. It is
// empty when the ruling had no text.
func rulingForWorker(run *runDoc, t *taskDoc) string {
	if q := t.QueuedRetry; q != nil && q.ReviewerRerun && q.By.Reason != "" {
		return fmt.Sprintf("Ruling of the %s, who ordered this review again:\n%s", rulerTitle(q.By.Actor), q.By.Reason)
	}
	_, judged := newestRejection(run, t)
	if judged == nil || judged.Operator == nil || judged.Operator.Action != seam.DAGActionRetryAt || judged.Operator.RulingReason == "" {
		return ""
	}
	return fmt.Sprintf("Ruling of the %s on this rejection:\n%s\nWhere the ruling and the reviewer's reasons disagree, follow the ruling.",
		rulerTitle(judged.Operator.Actor), judged.Operator.RulingReason)
}

func rulerTitle(actor string) string {
	if actor == rulerParentAgent {
		return "orchestrator"
	}
	return actor
}

func newestRejection(run *runDoc, t *taskDoc) (*verdictDoc, *attemptDoc) {
	rv := reviewerOf(run, t)
	if rv == nil {
		return nil, nil
	}
	v := latestVerdict(rv)
	if v == nil || v.Decision != seam.DAGVerdictReject {
		return nil, nil
	}
	_, judged := run.attempt(v.ReviewedAttemptID)
	if judged == nil {
		return nil, nil
	}
	return v, judged
}

// earlierVerdicts gives a reviewer that runs again what its earlier attempts
// decided, oldest first. Together they have the bound of a dependency's report;
// the oldest are left out first, and the text says how many.
func earlierVerdicts(run *runDoc, t *taskDoc) (note string, kept, omitted int) {
	if t.Spec.Reviews == "" {
		return "", 0, 0
	}
	var rows []string
	for _, a := range t.Attempts {
		if a.Verdict == nil {
			continue
		}
		judged := 0
		if _, x := run.attempt(a.Verdict.ReviewedAttemptID); x != nil {
			judged = x.Ordinal
		}
		rows = append(rows, fmt.Sprintf("Verdict on attempt %d: %s.\n%s", judged, a.Verdict.Decision, a.Verdict.Reasons))
	}
	if len(rows) == 0 {
		return "", 0, 0
	}
	size := 0
	for i := len(rows) - 1; i >= 0 && size+len(rows[i]) <= dependencyFinalTextMax; i-- {
		size += len(rows[i])
		kept++
	}
	omitted = len(rows) - kept
	head := fmt.Sprintf("This review of task %q ran before. Its earlier verdicts, oldest first:", t.Spec.Reviews)
	if omitted > 0 {
		head += fmt.Sprintf(" (the %d oldest are left out: together they are over %d bytes)", omitted, dependencyFinalTextMax)
	}
	return head + "\n\n" + strings.Join(rows[omitted:], "\n\n") +
		"\n\nFirst check every finding above against the new result, then look for new ones.", kept, omitted
}
