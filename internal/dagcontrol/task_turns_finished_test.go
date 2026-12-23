package dagcontrol_test

import (
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// wantFinished checks a build task that ended in its first turn: one attempt
// with one result, and the report for the task that depends on it.
func wantFinished(t *testing.T, r *turnRig, id seam.OpaqueID, report string) {
	t.Helper()
	r.untilState(id, "use", "completed")
	task := r.task(id, "build")
	if a := task.Attempts; task.State != "completed" || len(a) != 1 || a[0].State != "completed" || a[0].Turn != 1 || len(a[0].Results) != 1 {
		t.Fatalf("task %s, attempts = %+v", task.State, a)
	}
	if turns := r.provider.seen("use"); len(turns) != 1 || strings.Count(turns[0].input, report) != 1 {
		t.Fatalf("the dependent did not get the report once: %+v", turns)
	}
}

// The call ends the task, however the message after it ends. A provider that
// refuses it is TestAFailureAfterTaskCompleteLeavesTheTaskFinished.
func TestAReportStandsHoweverTheClosingMessageEnds(t *testing.T) {
	for name, code := range map[string]seam.Code{"stream lost": seam.CodeStreamTerminalLost, "money limit": seam.CodeMoneyLimit, "request limit": seam.CodeRequestLimit} {
		t.Run(name, func(t *testing.T) {
			r := openTurnRig(t, t.TempDir(), map[string][]reply{
				"build": {
					{calls: []seam.ToolCall{complete("Built it.")}},
					{fail: &seam.TypedError{Code: code, Phase: seam.PhaseProvider, Retryability: seam.RetryExplicitPolicyOnly, Fallback: seam.FallbackNever,
						Resumption: seam.ResumptionManual, Presentation: seam.PresentationUserAction, Message: "the closing message ended early"}},
				},
				"use": {{calls: []seam.ToolCall{complete("Used it.")}}, {text: "Used."}},
			})
			id := r.submit(seam.DAGTaskSpec{Key: "build"}, seam.DAGTaskSpec{Key: "use", DependsOn: []string{"build"}})
			wantFinished(t, r, id, "Built it.")
			wantOneWake(t, r, 2)
			r.until("the parent's report", func() bool { return strings.Contains(r.parentText(), "Built it.") })
		})
	}
}

func TestAReportStandsOverARestartInTheClosingMessage(t *testing.T) {
	r, id := afterRestart(t, "closing", []reply{{text: "Must not run."}}, func(r *turnRig) {
		r.provider.script["use"] = []reply{{calls: []seam.ToolCall{complete("Used it.")}}, {text: "Used."}}
	})
	r.untilState(id, "use", "completed")
	wantTurns(t, r, "play", 0)
	task := r.task(id, "play")
	if a := task.Attempts; task.State != "completed" || len(a) != 1 || a[0].Turn != 2 || len(a[0].Results) != 2 {
		t.Fatalf("task %s, attempts = %+v", task.State, a)
	}
	input := r.provider.seen("use")[0].input
	for _, want := range []string{"Built it all.", "FULL REPORT before the restart."} {
		if strings.Count(input, want) != 1 {
			t.Fatalf("the dependent's input has %q %d times:\n%s", want, strings.Count(input, want), input)
		}
	}
	r.until("the run to complete", func() bool { return r.run(id).State == "completed" })
}

func (r *turnRig) cancel(id seam.OpaqueID, key string) {
	r.t.Helper()
	if _, err := r.service.ControlDAG(r.ctx, seam.DAGTaskCommand{Endpoint: r.endpoint, CommandID: seam.NewOpaqueID(), Action: seam.DAGActionCancel, RunID: id, TaskID: r.task(id, key).TaskID}); err != nil {
		r.t.Fatal(err)
	}
}

// A Stop that comes after the report stops the closing message, not the task.
func TestAStopAfterTheReportLeavesTheTaskFinished(t *testing.T) {
	r := openTurnRig(t, t.TempDir(), map[string][]reply{
		"build": {{calls: []seam.ToolCall{complete("Built it.")}}, {text: "never", wait: make(chan struct{})}},
		"use":   {{calls: []seam.ToolCall{complete("Used it.")}}, {text: "Used."}},
	})
	id := r.submit(seam.DAGTaskSpec{Key: "build"}, seam.DAGTaskSpec{Key: "use", DependsOn: []string{"build"}})
	r.until("the closing message", func() bool { return len(r.provider.seen("build")) == 1 && r.provider.left("build") == 0 })
	r.cancel(id, "build")
	wantFinished(t, r, id, "Built it.")
	wantOneWake(t, r, 2)
}

// A Stop that came first is the outcome: the report that arrives after it is
// not recorded, so nothing can take it for a finished task.
func TestAReportAfterAStopIsRefused(t *testing.T) {
	r := openTurnRig(t, t.TempDir(), map[string][]reply{"play": {{calls: []seam.ToolCall{complete("Too late.")}, wait: make(chan struct{}), deaf: true}, {text: "Done."}}})
	id := r.submit(seam.DAGTaskSpec{Key: "play"})
	r.until("the first turn", func() bool { return len(r.provider.seen("play")) == 1 })
	var attempt seam.DAGAttemptSnapshot
	r.until("the worker's operation", func() bool { attempt = r.task(id, "play").Attempts[0]; return attempt.OperationID != "" })
	worker := seam.LiveControlActor{OperationID: attempt.OperationID, StandingAgentID: seam.StandingAgentID, ConfigRevision: seam.ConfigRevisionInt(int64(attempt.ConfigRevision)), Origin: *r.provider.seen("play")[0].origin}
	stopped, stop := context.WithCancelCause(r.ctx)
	stop(seam.CancelRequest{Actor: seam.CancelActorOperator, Via: "test"})
	if _, err := r.store.CompleteTask(stopped, worker, "Too late."); err == nil || !strings.Contains(err.Error(), "stopped before it was finished") {
		t.Fatalf("a report after the Stop of its turn: %v", err)
	}
	r.cancel(id, "play")
	if task := r.untilState(id, "play", "cancelled"); len(task.Attempts[0].Reports) != 0 {
		t.Fatalf("reports = %+v", task.Attempts[0].Reports)
	}
	wantOneWake(t, r, 1)
	wantTurns(t, r, "play", 1)
}
