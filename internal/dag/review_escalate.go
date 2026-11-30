package dag

import (
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxEscalationSteps = 2

// rejectionNote tells the next attempt's worker why the last one was rejected.
func rejectionNote(p *pendingEscalation) string {
	return "A reviewer rejected the previous attempt of this task. Their reasons:\n" + p.Reasons + "\nAddress them in this attempt."
}

func rulingInput(p *pendingEscalation) string {
	if p == nil || p.Ruling == "" {
		return ""
	}
	return fmt.Sprintf("Orchestrator ruling on this review (ruled by %s at %s):\n%s", rulerLabel(p.Actor), p.RuledAt, p.Ruling)
}

// recordEscalation writes the receipt for an attempt a reviewer's rejection
// caused, on the new attempt, in the run log and in the debug log, and clears
// the task's pending order. It runs inside the admission's mutate.
func recordEscalation(r *runDoc, t *taskDoc, a *attemptDoc, plan taskAdmissionPlan) {
	t.PendingNote, t.ReviewContext = nil, nil
	p := plan.Escalation
	if p == nil {
		return
	}
	to := -1 // a pinned model has no level
	if plan.Level != nil {
		to = *plan.Level
	}
	actor := p.Actor
	if actor == "" {
		actor = "reviewer"
	}
	a.Escalation = &seam.DAGEscalationReceipt{ReviewerTaskID: p.ReviewerTaskID, ReviewerAttemptID: p.ReviewerAttemptID,
		FromLevel: p.FromLevel, ToLevel: to, AccountID: plan.PoolAccount, Model: plan.PoolModel, Reasons: summarize80(p.Reasons), Actor: actor, CreatedAt: time.Now().UTC()}
	t.Pending = nil
	r.appendLog("review_escalated", string(t.ID), string(a.ID),
		fmt.Sprintf("by %s: attempt %d level %d->%d model %s account %s: %s", rulerLabel(actor), a.Ordinal, p.FromLevel, to, plan.PoolModel, plan.PoolAccount, summarize80(p.Reasons)), "")
}

// summarize80 is the first line of text, cut to 80 bytes on a rune boundary.
func summarize80(s string) string {
	for i, c := range s {
		if c == '\n' {
			s = s[:i]
			break
		}
	}
	return cutText(s, 80)
}

// cutText cuts s to at most n bytes on a rune boundary, marking the cut.
func cutText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "..."
}
