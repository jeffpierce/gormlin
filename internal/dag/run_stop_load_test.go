package dag

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The saved shape of a run stopped before Stop settled held tasks: the Stop
// is recorded, a task's attempt ended held and its cancel answered not_found,
// and the run reads held forever.
func stuckStoppedRun() *runDoc {
	held := stopSettleAttempt("a-held", "held", "held")
	held.CancelRequested, held.CancelResponse = true, string(seam.CancelNotFound)
	run := &runDoc{RunID: "run", Title: "stuck stop", CreatedAt: now(), GoalID: "goal", StopRequested: true, State: "held",
		Tasks: []*taskDoc{
			stopSettleTask("done", "completed", stopSettleAttempt("a-done", "completed", "completed")),
			stopSettleTask("held", "held", held),
			{ID: "later", Key: "later", State: "cancelled", Reason: reasonStoppedBeforeAdmission},
		},
		Cancels: []*cancelDoc{{CommandID: "cancel", TaskID: "held", AttemptID: "a-held", WorkOriginID: held.WorkOriginID, Response: string(seam.CancelNotFound), CreatedAt: now()}},
	}
	return run
}

func loadedStopReceipts(t *testing.T, logs *bytes.Buffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var entry map[string]any
		if line == "" || json.Unmarshal([]byte(line), &entry) != nil || entry["msg"] != "dag stopped run settled at load" {
			continue
		}
		out = append(out, entry)
	}
	return out
}

func TestLoadSettlesAStoppedRunLeftHeld(t *testing.T) {
	ctx := context.Background()
	h, err := openDAGTestHomes(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = (&Store{homes: h, log: slog.Default()}).persist(stuckStoppedRun()); err != nil {
		t.Fatal(err)
	}
	if job, _ := h.Jobs.Read("run"); job.State != jobfiles.StateHeld {
		t.Fatalf("fixture must start held, got %q", job.State)
	}

	var logs bytes.Buffer
	s := &Store{homes: h, log: slog.New(slog.NewJSONHandler(&logs, nil))}
	outstanding, err := s.ReadGoalDAGRuns(ctx, seam.GoalDAGRunQuery{GoalID: "goal", StandingAgentID: "agent"})
	if err != nil || len(outstanding) != 0 {
		t.Fatalf("the settled run is no longer the goal's outstanding work: %+v %v", outstanding, err)
	}
	job, err := h.Jobs.Read("run")
	if err != nil || job.State != jobfiles.StateCancelled || job.Cause != "" {
		t.Fatalf("the saved envelope must read cancelled: %+v %v", job, err)
	}
	var saved runDoc
	if err = json.Unmarshal(job.Body, &saved); err != nil {
		t.Fatal(err)
	}
	if held := saved.task("held"); saved.State != "cancelled" || held.State != "cancelled" || held.Reason != reasonStoppedWhileHeld {
		t.Fatalf("the saved run must end with its held task cancelled: run %q task %+v", saved.State, held)
	}
	receipts := loadedStopReceipts(t, &logs)
	if len(receipts) != 1 || receipts[0]["receipt"] != true || receipts[0]["run_id"] != "run" ||
		receipts[0]["tasks_cancelled"] != float64(1) || receipts[0]["reason"] != reasonStoppedWhileHeld {
		t.Fatalf("one INFO receipt names the run, the tasks cancelled and the reason: %+v", receipts)
	}

	logs.Reset()
	again := &Store{homes: h, log: slog.New(slog.NewJSONHandler(&logs, nil))}
	if _, err = again.ReadGoalDAGRuns(ctx, seam.GoalDAGRunQuery{GoalID: "goal", StandingAgentID: "agent"}); err != nil {
		t.Fatal(err)
	}
	if receipts = loadedStopReceipts(t, &logs); len(receipts) != 0 {
		t.Fatalf("a settled run is not settled again at the next load: %+v", receipts)
	}
}

// A run whose worker a restart cut off asks nobody anything. An older build
// saved it as held; the first load shows it interrupted, and its dependent
// still waits. A run with a worker's question open stays held.
func TestLoadShowsACutOffRunAsInterrupted(t *testing.T) {
	h, err := openDAGTestHomes(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	old := &Store{homes: h, log: slog.Default()}
	for id, second := range map[string]*taskDoc{
		"cut":    {ID: "after", Key: "after", State: "pending"},
		"asking": {ID: "ask", Key: "ask", State: "held", Reason: "operator_wait"},
	} {
		run := &runDoc{RunID: seam.OpaqueID(id), Title: id, CreatedAt: now(), GoalID: "goal", State: "held",
			Tasks: []*taskDoc{{ID: "work", Key: "work", State: "interrupted"}, second}}
		if err = old.persist(run); err != nil {
			t.Fatal(err)
		}
	}
	s := &Store{homes: h, log: slog.Default()}
	outstanding, err := s.ReadGoalDAGRuns(context.Background(), seam.GoalDAGRunQuery{GoalID: "goal", StandingAgentID: "agent"})
	if err != nil || len(outstanding) != 1 || outstanding[0].RunID != "asking" {
		t.Fatalf("only the run with an open question is still the goal's work: %+v %v", outstanding, err)
	}
	for id, want := range map[string]string{"cut": jobfiles.StateInterrupted, "asking": jobfiles.StateHeld} {
		job, readErr := h.Jobs.Read(id)
		var saved runDoc
		if readErr != nil || json.Unmarshal(job.Body, &saved) != nil || job.State != want || saved.State != want {
			t.Fatalf("run %s: envelope %q, run %q, want %q (%v)", id, job.State, saved.State, want, readErr)
		}
		if id == "cut" && saved.task("after").State != "pending" {
			t.Fatalf("the dependent must keep waiting: %+v", saved.task("after"))
		}
	}
}
