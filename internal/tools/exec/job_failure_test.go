package exec

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func execUnitEvent(t *testing.T, result tools.ToolResult) map[string]any {
	t.Helper()
	var logs bytes.Buffer
	_, unit := diag.StartUnit(context.Background(), slog.New(slog.NewJSONHandler(&logs, nil)),
		diag.UnitSpec{Kind: tools.UnitKindToolRun, Module: seam.ModuleTools})
	tools.RecordCall(unit, tools.ToolCall{Name: "exec"}, result)
	unit.End(nil)
	var event map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(logs.Bytes()), &event); err != nil {
		t.Fatalf("one JSON event: %v %s", err, logs.String())
	}
	return event
}

// Sol (3): a foreground Jobs call's cancellation, interruption and execution
// deadline reach its unit event with the job's reason, and an outcome Jobs
// could not confirm is an unknown effect (Recent problems) whatever the exit.
func TestForegroundJobEndReachesTheUnitEvent(t *testing.T) {
	terminal := func(outcome seam.JobOutcome, reason string) seam.JobForegroundResult {
		var o seam.JobForegroundResult
		o.Status.Job.State, o.Status.Job.Outcome, o.Status.Job.ReasonCode = seam.JobTerminal, outcome, reason
		o.Waiter.State = seam.JobWaiterTerminal
		return o
	}
	deadline := terminal(seam.JobCancelled, "cancel_requested_group_stopped")
	deadline.Waiter.FenceReason = seam.JobFenceExecutionDeadline
	unconfirmed := terminal(seam.JobSucceeded, "")
	unconfirmed.Status.Job.ExternalOutcomeUnconfirmed = true
	var parentStop seam.JobForegroundResult
	parentStop.Status.Job.State = seam.JobState("running")
	parentStop.Waiter.State, parentStop.Waiter.FenceReason = seam.JobWaiterTerminal, seam.JobFenceParentCancelled
	for _, tc := range []struct {
		name                        string
		observation                 seam.JobForegroundResult
		level, outcome, effect, typ string
		detail                      string
	}{
		{"execution deadline", deadline, "ERROR", "timeout", "unknown", causeJobTimeout, "job cancelled: cancel_requested_group_stopped"},
		{"cancelled", terminal(seam.JobCancelled, "cancel_requested"), "WARN", "cancelled", "unknown", causeJobCancelled, "job cancelled: cancel_requested"},
		{"interrupted", terminal(seam.JobInterrupted, "host_restarted"), "ERROR", "failed", "unknown", causeJobInterrupted, "job interrupted: host_restarted"},
		{"parent stopped the wait", parentStop, "WARN", "cancelled", "unknown", causeJobCancelled, "job running: parent_cancelled"},
		{"far side unconfirmed", unconfirmed, "WARN", "completed", "unknown", causeJobUnconfirmed, "job succeeded"},
	} {
		event := execUnitEvent(t, tools.ToolResult{IsError: foregroundObservationIsError(tc.observation),
			Failure: foregroundFailure(tc.observation)})
		cause, _ := event["cause"].(map[string]any)
		if event["level"] != tc.level || event["outcome"] != tc.outcome || event["effect_state"] != tc.effect ||
			cause["type"] != tc.typ || cause["detail"] != tc.detail {
			t.Errorf("%s: event = %v", tc.name, event)
		}
	}
	if event := execUnitEvent(t, tools.ToolResult{IsError: true,
		Failure: foregroundFailure(terminal(seam.JobFailed, "exit_nonzero"))}); event["level"] != "INFO" || event["effect_state"] != "observed" {
		t.Errorf("a command that failed on its own should stay routine: %v", event)
	}
	direct := Result{ErrorCode: codeToolTimeout, Error: "command timed out after 30s"}
	if event := execUnitEvent(t, tools.ToolResult{IsError: true, Failure: runFailure(direct)}); event["outcome"] != "timeout" ||
		event["effect_state"] != "unknown" {
		t.Errorf("direct run timeout: %v", event)
	}
}
