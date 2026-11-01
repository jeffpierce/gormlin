package exec

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestCompactForegroundTerminalFailureHasOneUsefulProjection(t *testing.T) {
	created := time.Date(2026, 9, 22, 10, 0, 0, 0, time.UTC)
	job := seam.JobRecord{
		JobTarget:      seam.JobTarget{JobID: "job-1", JobAttemptID: "attempt-1"},
		JobStartIntent: seam.JobStartIntent{Command: seam.JobCommand{Runtime: "pwsh", ResolvedWorkdir: `C:\repo`}},
		CreatedAt:      created,
	}
	statusJob := job
	statusJob.State = seam.JobTerminal
	statusJob.Outcome = seam.JobFailed
	statusJob.ReasonCode = "process_not_created"
	statusJob.Cause = "create_process: Access is denied."
	statusJob.UpdatedAt = created.Add(133 * time.Millisecond)
	result := compactForeground(job, seam.JobForegroundResult{
		Status: seam.JobStatus{Job: statusJob},
		Waiter: seam.JobWaiter{State: seam.JobWaiterTerminal},
	})
	encoded, err := tools.JSONResult(result)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]any
	if err := json.Unmarshal([]byte(encoded.Content), &wire); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"admission", "observation", "output", "parts", "result", "producer", "binding"} {
		if _, found := wire[key]; found {
			t.Errorf("unexpected duplicated or internal field %q", key)
		}
	}
	for key, want := range map[string]any{
		"job_id": "job-1", "job_attempt_id": "attempt-1", "status": "terminal",
		"job_state": "terminal", "waiter_state": "terminal", "outcome": "failed",
		"reason_code": "process_not_created", "error": "create_process: Access is denied.", "runtime": "pwsh", "cwd": `C:\repo`,
		"duration_ms": float64(133), "output_state": "unavailable", "truncated": false,
	} {
		if wire[key] != want {
			t.Errorf("%s = %v, want %v", key, wire[key], want)
		}
	}
	if wire["exit_code"] != nil {
		t.Errorf("unknown exit_code = %v, want null", wire["exit_code"])
	}
}

func TestCompactForegroundTransferSaysInProgress(t *testing.T) {
	job := seam.JobRecord{JobTarget: seam.JobTarget{JobID: "job-2", JobAttemptID: "attempt-2"}}
	statusJob := job
	statusJob.State = seam.JobRunning
	result := compactForeground(job, seam.JobForegroundResult{
		Status: seam.JobStatus{Job: statusJob},
		Waiter: seam.JobWaiter{State: seam.JobWaiterTransferred},
	})
	if result.Status != "in_progress" || result.OutputState != "in_progress" || result.WaiterState != seam.JobWaiterTransferred {
		t.Fatalf("transferred result = %+v", result)
	}
	if result.Outcome != nil || result.ExitCode != nil || result.DurationMS != nil {
		t.Fatalf("transferred result invented terminal values: %+v", result)
	}
}

func TestForegroundOutputStateDistinguishesCompletionAndLoss(t *testing.T) {
	complete := &seam.JobOutputCoverage{Closed: true, DrainComplete: true}
	if got := foregroundOutputState(seam.JobTerminal, complete, foregroundOutput{}); got != "complete" {
		t.Fatalf("complete output = %q", got)
	}
	if got := foregroundOutputState(seam.JobTerminal, complete, foregroundOutput{Truncated: true}); got != "truncated" {
		t.Fatalf("truncated output = %q", got)
	}
	lost := &seam.JobOutputCoverage{Closed: true, DrainComplete: true, DroppedBytes: 41, LossReasons: []string{"queue_overflow"}}
	if got := foregroundOutputState(seam.JobTerminal, lost, foregroundOutput{LossSpans: []outputLossSpan{{Start: 446, End: 487, Reason: "queue_overflow"}}}); got != "lost" {
		t.Fatalf("lost output = %q", got)
	}
	if got := foregroundOutputState(seam.JobTerminal, &seam.JobOutputCoverage{Closed: true}, foregroundOutput{}); got != "partial" {
		t.Fatalf("undrained output = %q", got)
	}
	if got := foregroundOutputState(seam.JobRunning, complete, foregroundOutput{}); got != "in_progress" {
		t.Fatalf("running output = %q", got)
	}
}
