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

const reviewerRerunReason = "reviewer run again"

// The queue is cleared at reservation. Follow failed replacements back to
// that reservation, never across a finished review or a newer order.
func reviewOrder(t *taskDoc) (actor, text string) {
	if q := t.QueuedRetry; q != nil && q.ReviewerRerun {
		return q.By.Actor, q.By.Reason
	}
	for i := len(t.Attempts) - 1; i >= 0; i-- {
		a := t.Attempts[i]
		if a.State != "failed" || a.Verdict != nil {
			break
		}
		if op := a.Operator; op != nil && op.Action == seam.DAGActionRetryAt {
			if op.Reason == reviewerRerunReason {
				return op.Actor, op.RulingReason
			}
			break
		}
	}
	return "", ""
}

// rulingForWorker is the text of the retry_at that ordered this attempt. It is
// empty when the ruling had no text.
func rulingForWorker(run *runDoc, t *taskDoc) string {
	if actor, text := reviewOrder(t); text != "" {
		return fmt.Sprintf("Ruling of the %s, who ordered this review again:\n%s", rulerTitle(actor), text)
	}
	_, judged := newestRejection(run, t)
	ruling := rulingOnRejection(judged)
	if ruling == "" {
		return ""
	}
	return ruling + "\nWhere the ruling and the reviewer's reasons disagree, follow the ruling."
}

// rulingOnRejection is the text of the retry_at that answered the rejection of
// an attempt, or empty when there was none.
func rulingOnRejection(judged *attemptDoc) string {
	if judged == nil || judged.Operator == nil || judged.Operator.Action != seam.DAGActionRetryAt || judged.Operator.Reason == reviewerRerunReason || judged.Operator.RulingReason == "" {
		return ""
	}
	return fmt.Sprintf("Ruling of the %s on this rejection:\n%s", rulerTitle(judged.Operator.Actor), judged.Operator.RulingReason)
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
// decided and how each rejection was ruled on, oldest first. Together they have the bound of a dependency's report;
// the oldest are left out first, and the text says how many.
func earlierVerdicts(run *runDoc, t *taskDoc) (note string, kept, omitted int) {
	if t.Spec.Reviews == "" {
		return "", 0, 0
	}
	var rows []string
	ruled := ""
	for _, a := range t.Attempts {
		if a.Verdict == nil {
			continue
		}
		_, judged := run.attempt(a.Verdict.ReviewedAttemptID)
		ordinal := 0
		if judged != nil {
			ordinal = judged.Ordinal
		}
		row := fmt.Sprintf("Verdict on attempt %d: %s.\n%s", ordinal, a.Verdict.Decision, a.Verdict.Reasons)
		if ruling := rulingOnRejection(judged); ruling != "" {
			row += "\n" + ruling
			ruled = " A finding a ruling set aside is settled; do not reject for it again."
		}
		rows = append(rows, row)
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
		"\n\nFirst check every finding above against the new result, then look for new ones." + ruled, kept, omitted
}
