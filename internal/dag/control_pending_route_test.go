package dag

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestUnstartedTaskControlsUseRealControlRoutes(t *testing.T) {
	for _, state := range []string{"pending", "ready", "held"} {
		t.Run("cancel "+state, func(t *testing.T) {
			f := newRetryFixture(t)
			setUnstartedControlState(t, f, state)
			text := pendingControlRouteText(t, f, seam.DAGActionCancel, seam.OpaqueID("cancel-before-start-"+state))
			if !strings.Contains(text, `"disposition":"cancelled"`) {
				t.Fatalf("cancel route response = %s", text)
			}
			run, err := f.state()
			if err != nil || run.task("after").State != "cancelled" || len(run.task("after").Attempts) != 0 {
				t.Fatalf("cancelled %s task = %+v, %v", state, run.task("after"), err)
			}
			if line := f.logs.String(); !strings.Contains(line, "cause=operator_cancelled_before_start") {
				t.Fatalf("missing cause on the unstarted cancel receipt: %s", line)
			}
		})
		t.Run("retry "+state, func(t *testing.T) {
			f := newRetryFixture(t)
			setUnstartedControlState(t, f, state)
			text := pendingControlRouteText(t, f, seam.DAGActionRetry, seam.OpaqueID("retry-before-start-"+state))
			if !strings.Contains(text, `"disposition":"not_started"`) {
				t.Fatalf("retry route response = %s", text)
			}
			run, err := f.state()
			if err != nil || run.task("after").State != state || len(run.task("after").Attempts) != 0 {
				t.Fatalf("retry changed the unstarted %s task = %+v, %v", state, run.task("after"), err)
			}
			if line := f.logs.String(); !strings.Contains(line, "DAG retry found task not started") ||
				!strings.Contains(line, "cause=task_has_no_attempt") || !strings.Contains(line, "effect=no-op") {
				t.Fatalf("missing cause on the retry receipt: %s", line)
			}
		})
	}
}

func TestCancelHeldNeverStartedTaskClearsConflictForCleanup(t *testing.T) {
	f := newRetryFixture(t)
	if err := f.s.mutate(f.run, func(r *runDoc) error {
		task := r.task("after")
		task.State = "held"
		task.MergeConflict = &mergeConflictDoc{ID: "hold", NotificationOwed: true}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	text := pendingControlRouteText(t, f, seam.DAGActionCancel, "cancel-held-conflict")
	if !strings.Contains(text, `"disposition":"cancelled"`) {
		t.Fatalf("cancel route response = %s", text)
	}
	run, err := f.state()
	if err != nil || run.task("after").State != "cancelled" || run.task("after").MergeConflict != nil ||
		!terminalTaskForCleanup(run.task("after")) {
		t.Fatalf("cancelled held task still blocks cleanup: task=%+v err=%v", run.task("after"), err)
	}
}

func setUnstartedControlState(t *testing.T, f *retryFixture, state string) {
	t.Helper()
	if err := f.s.mutate(f.run, func(r *runDoc) error {
		r.task("after").State = state
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func pendingControlRouteText(t *testing.T, f *retryFixture, action seam.DAGTaskAction, command seam.OpaqueID) string {
	t.Helper()
	out, err := f.s.ControlDAG(f.ctx, seam.DAGTaskCommand{
		Endpoint: f.endpoint, CommandID: command, Action: action, RunID: f.run, TaskID: "after",
	})
	if err != nil {
		t.Fatalf("DAG %s route: %v", action, err)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("render DAG %s route response: %v", action, err)
	}
	return string(raw)
}
