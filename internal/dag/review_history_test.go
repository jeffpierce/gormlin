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

func TestEarlierVerdictsKeepTheBoundOfAReport(t *testing.T) {
	run, _, check := reviewedRun(10, maxReportText)
	note, kept, omitted := earlierVerdicts(run, check)
	if kept+omitted != 10 || omitted != 3 || len(note) > dependencyFinalTextMax+1<<10 {
		t.Fatalf("kept %d, left out %d, %d bytes", kept, omitted, len(note))
	}
	if !strings.Contains(note, "(the 3 oldest are left out: together they are over 32768 bytes)") {
		t.Fatalf("the note does not say what was cut: %.300s", note)
	}
	if strings.Contains(note, "finding 3 ") || !strings.Contains(note, "Verdict on attempt 4: reject.\nfinding 4 ") || strings.Index(note, "finding 4 ") > strings.Index(note, "finding 10 ") {
		t.Fatal("the newest verdicts were not kept in order")
	}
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

func TestIgnoredFilesNoteOnlyWhereThereAreWorktrees(t *testing.T) {
	run := &runDoc{}
	if note := ignoredFilesNote(run); note != "" {
		t.Fatalf("a run without a workspace is told of worktrees: %q", note)
	}
	run.Workspace = &seam.DAGRunWorkspace{Selection: seam.AcceptedWorkspace{Path: "/work"}}
	if ignoredFilesNote(run) == "" {
		t.Fatal("a run that may get worktrees is not told what happens to ignored files")
	}
	if run.Isolation = "none"; ignoredFilesNote(run) != "" {
		t.Fatal("a run without git is told of worktrees")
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
	history, _, _ := earlierVerdicts(run, audit)
	if note := rulingForWorker(run, check); note != "" || strings.Contains(history, "Ruling") {
		t.Fatalf("worker %q, reviewer %q", note, history)
	}
}
