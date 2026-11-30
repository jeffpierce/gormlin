package jobs

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type eventLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *eventLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

// records returns every JSON record written, and the unit.end ones apart.
func (l *eventLog) records(t *testing.T) (all []map[string]any, units []map[string]any) {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, line := range strings.Split(strings.TrimSpace(l.buf.String()), "\n") {
		if line == "" {
			continue
		}
		var r map[string]any
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("bad record %q: %v", line, err)
		}
		all = append(all, r)
		if r["msg"] == "unit.end" {
			units = append(units, r)
		}
	}
	return all, units
}

var terminalOwner = seam.HostProcessIdentity{MachineID: "machine", PID: 7, CreationToken: "token"}

// terminalRig is a store logging JSON at floor, holding one running job.
func terminalRig(t *testing.T, floor slog.Level, unconfirmed bool) (*Store, *eventLog, seam.JobTarget) {
	t.Helper()
	h, err := homes.Open(t.TempDir(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	logs := &eventLog{}
	s := NewStore(h, slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: floor})))
	target := seam.JobTarget{JobID: "job-1", JobAttemptID: "attempt-1"}
	at := time.Now().UTC().Add(-1500 * time.Millisecond)
	b := body{Record: seam.JobRecord{JobTarget: target, ReceiptID: "receipt", State: seam.JobRunning,
		JobStartIntent: seam.JobStartIntent{Owner: terminalOwner, Producer: seam.JobProducer{
			PrincipalID: "principal", OperationID: "op-1", ToolCallID: "tool-1", Kind: "agent"}},
		Process:                    &seam.HostProcessIdentity{MachineID: "machine", PID: 42, CreationToken: "child"},
		ExternalOutcomeUnconfirmed: unconfirmed, CreatedAt: at, UpdatedAt: at}}
	if err := s.save(b); err != nil {
		t.Fatal(err)
	}
	return s, logs, target
}

func exitWith(code int64) *seam.JobProcessExit {
	return &seam.JobProcessExit{RootExited: true, RootExitCode: &code, GroupEmpty: true, OutputDrainComplete: true, ObservedAt: time.Now().UTC()}
}

func failedSettlement() seam.JobSettlement {
	return seam.JobSettlement{Outcome: seam.JobFailed, ReasonCode: "root_nonzero_group_empty", Cause: "exit status 3", Exit: exitWith(3)}
}

func field(t *testing.T, ev map[string]any, key string) any {
	t.Helper()
	f, _ := ev["fields"].(map[string]any)
	return f[key]
}

// A job that exits non-zero ends in one terminal event carrying its operation
// id, exit, duration and cause; it is the job's result, not a Gormlin fault,
// so the unit completed and follows the floor. No per-transition, per-write or
// settled lines are written beside it.
func TestSettleWritesOneTerminalJobEvent(t *testing.T) {
	s, logs, target := terminalRig(t, slog.LevelInfo, false)
	if _, err := s.Settle(context.Background(), target, terminalOwner, failedSettlement()); err != nil {
		t.Fatal(err)
	}
	all, units := logs.records(t)
	if len(units) != 1 {
		t.Fatalf("want one unit event, got %d: %v", len(units), all)
	}
	for _, r := range all {
		if msg := r["msg"]; msg == "job lifecycle" || msg == "job file written" || msg == "job settled with container completion unconfirmed" {
			t.Fatalf("replaced line still written: %v", r)
		}
	}
	ev := units[0]
	if ev["unit_kind"] != unitJobSettle || ev["operation_id"] != "op-1" || ev["outcome"] != "completed" ||
		ev["effect_state"] != "committed" || ev["level"] != "INFO" {
		t.Fatalf("terminal event: %v", ev)
	}
	if field(t, ev, "job_outcome") != "failed" || field(t, ev, "exit_code") != float64(3) || field(t, ev, "job_id") != "job-1" {
		t.Fatalf("job facts: %v", ev["fields"])
	}
	if ms, _ := field(t, ev, "job_ms").(float64); ms < 1000 {
		t.Fatalf("job_ms = %v, want the admission-to-terminal time", field(t, ev, "job_ms"))
	}
	cause, _ := ev["cause"].(map[string]any)
	if cause["type"] != "root_nonzero_group_empty" || cause["detail"] != "exit status 3" {
		t.Fatalf("cause: %v", ev["cause"])
	}
	stages, _ := ev["stage_ms"].(map[string]any)
	if _, ok := stages["file_write"]; !ok {
		t.Fatalf("the terminal write is not on the event: %v", ev["stage_ms"])
	}
}

// At the default WARN floor a routine job end, even a failed job, writes
// nothing: it is not an operator problem.
func TestRoutineJobEndFollowsTheFloor(t *testing.T) {
	s, logs, target := terminalRig(t, slog.LevelWarn, false)
	if _, err := s.Settle(context.Background(), target, terminalOwner, failedSettlement()); err != nil {
		t.Fatal(err)
	}
	if all, _ := logs.records(t); len(all) != 0 {
		t.Fatalf("routine end written above the floor: %v", all)
	}
}

// A settled job whose container completion is unconfirmed is an operator's
// to check: WARN at every floor, marked actionable.
func TestUnconfirmedContainerIsOperatorActionable(t *testing.T) {
	s, logs, target := terminalRig(t, slog.LevelWarn, true)
	if _, err := s.Settle(context.Background(), target, terminalOwner, seam.JobSettlement{
		Outcome: seam.JobInterrupted, ReasonCode: "owned_cleanup_recovered", Exit: exitWith(0)}); err != nil {
		t.Fatal(err)
	}
	_, units := logs.records(t)
	if len(units) != 1 || units[0]["level"] != "WARN" || units[0]["operator_actionable"] != true ||
		field(t, units[0], "external_outcome_unconfirmed") != true {
		t.Fatalf("unconfirmed container end: %v", units)
	}
}

// A second settlement of a terminal job is a noop that keeps the first
// evidence; a wrong owner is refused with the store's code as the cause.
func TestSettleNoopAndRefusal(t *testing.T) {
	s, logs, target := terminalRig(t, slog.LevelInfo, false)
	ctx := context.Background()
	if _, err := s.Settle(ctx, target, terminalOwner, failedSettlement()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Settle(ctx, target, terminalOwner, failedSettlement()); err != nil {
		t.Fatal(err)
	}
	stranger := seam.HostProcessIdentity{MachineID: "other", PID: 9, CreationToken: "x"}
	if _, err := s.Settle(ctx, target, stranger, failedSettlement()); err == nil {
		t.Fatal("a stranger settled the job")
	}
	_, units := logs.records(t)
	if len(units) != 3 {
		t.Fatalf("want three unit events, got %v", units)
	}
	if units[1]["outcome"] != "noop" || units[1]["effect_state"] != "none" || field(t, units[1], "decision") != "already_terminal" {
		t.Fatalf("repeat settlement: %v", units[1])
	}
	cause, _ := units[2]["cause"].(map[string]any)
	if units[2]["outcome"] != "refused" || units[2]["effect_state"] != "none" || cause["code"] != string(seam.CodeJobDenied) ||
		units[2]["operation_id"] != "op-1" {
		t.Fatalf("wrong-owner settlement: %v", units[2])
	}
}

// A job that cannot be found still writes its event, with the target ids and
// the store's code; no operation id is known.
func TestSettleOfMissingJobWritesItsEvent(t *testing.T) {
	s, logs, _ := terminalRig(t, slog.LevelInfo, false)
	missing := seam.JobTarget{JobID: "nope", JobAttemptID: "a"}
	if _, err := s.Settle(context.Background(), missing, terminalOwner, failedSettlement()); err == nil {
		t.Fatal("settled a missing job")
	}
	_, units := logs.records(t)
	cause, _ := units[len(units)-1]["cause"].(map[string]any)
	if len(units) != 1 || units[0]["outcome"] != "refused" || field(t, units[0], "job_id") != "nope" || cause["code"] != string(seam.CodeJobMissing) {
		t.Fatalf("missing job: %v", units)
	}
}
