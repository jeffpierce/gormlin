package dag

import (
	"fmt"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// reviewedRun is a run whose reviewer rejected each of n attempts of the task it reviews.
func reviewedRun(n, reasonBytes int) (*runDoc, *taskDoc, *taskDoc) {
	build := &taskDoc{ID: "build", Key: "build"}
	check := &taskDoc{ID: "check", Key: "check", Spec: seam.DAGTaskSpec{Reviews: "build"}}
	for i := 1; i <= n; i++ {
		id := seam.OpaqueID(fmt.Sprintf("build-%d", i))
		build.Attempts = append(build.Attempts, &attemptDoc{ID: id, Ordinal: i, State: "completed"})
		reasons := fmt.Sprintf("finding %d ", i)
		reasons += strings.Repeat("x", max(0, reasonBytes-len(reasons)))
		check.Attempts = append(check.Attempts, &attemptDoc{ID: seam.OpaqueID(fmt.Sprintf("check-%d", i)), Ordinal: i, State: "completed",
			Verdict: &verdictDoc{Decision: seam.DAGVerdictReject, Reasons: reasons, ReviewedTaskID: "build", ReviewedAttemptID: id}})
	}
	return &runDoc{RunID: "run", Tasks: []*taskDoc{build, check}}, build, check
}

// The provider cuts off the attempt a rejection ordered; the one that replaces
// it is told the same.
func TestRejectionAndRulingSurviveAReplacedAttempt(t *testing.T) {
	run, build, _ := reviewedRun(1, 0)
	build.Attempts[0].Operator = &seam.DAGOperatorReceipt{Action: seam.DAGActionRetryAt, Actor: rulerParentAgent, RulingReason: "Only finding 1."}
	build.Attempts = append(build.Attempts, &attemptDoc{ID: "build-2", Ordinal: 2, State: "failed"})
	if note := rejectionNote(run, build); !strings.Contains(note, "rejected attempt 1 of this task. Their reasons:\nfinding 1 ") {
		t.Fatalf("rejection = %q", note)
	}
	if note := rulingForWorker(run, build); !strings.HasPrefix(note, "Ruling of the orchestrator on this rejection:\nOnly finding 1.\n") {
		t.Fatalf("ruling = %q", note)
	}
	run.task("check").Attempts[0].Verdict.Decision = seam.DAGVerdictAccept
	if note := rejectionNote(run, build) + rulingForWorker(run, build); note != "" {
		t.Fatalf("an accepted result was reported as rejected: %q", note)
	}
	run.task("check").Attempts[0].Verdict.Decision = seam.DAGVerdictReject
	build.Attempts[0].Operator.Action = seam.DAGActionCancelTask
	if note := rulingForWorker(run, build); note != "" {
		t.Fatalf("a ruling that ordered no attempt reached the worker: %q", note)
	}
}

func TestReviewRerunOrderSurvivesFailedReplacements(t *testing.T) {
	run, _, check := reviewedRun(1, 0)
	by := ruler{Actor: rulerParentAgent, Reason: "Ignore the lint debt."}
	check.QueuedRetry = &queuedRetryDoc{ReviewerRerun: true, By: by}
	want := rulingForWorker(run, check)
	if !strings.Contains(want, by.Reason) {
		t.Fatal(want)
	}
	check.QueuedRetry = nil
	check.Attempts = append(check.Attempts, &attemptDoc{ID: "check-2", State: "failed", Operator: ruling(seam.DAGTaskCommand{Action: seam.DAGActionRetryAt}, by, "reviewer run again")})
	for _, id := range []seam.OpaqueID{"check-3", "check-4"} {
		if got := rulingForWorker(run, check); got != want {
			t.Fatalf("%s got %q, want %q", id, got, want)
		}
		check.Attempts = append(check.Attempts, &attemptDoc{ID: id, State: "failed"})
	}
}

func TestReviewRerunOrderIsNotARulingOnALaterRejection(t *testing.T) {
	run, check, audit := reviewedRun(1, 0)
	check.Spec.Reviews = "source"
	check.Attempts[0].Operator = ruling(seam.DAGTaskCommand{Action: seam.DAGActionRetryAt}, ruler{Actor: rulerParentAgent, Reason: "Ignore the lint debt."}, "reviewer run again")
	history, _ := earlierVerdicts(run, audit)
	if note := rulingForWorker(run, check); note != "" || strings.Contains(history, "Ruling") {
		t.Fatalf("worker %q, reviewer %q", note, history)
	}
}
