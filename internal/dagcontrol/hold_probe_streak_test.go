package dagcontrol

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestFailedRunProgressProbeWarnsOnce(t *testing.T) {
	host, _, _ := eventService(t, nil)
	var logs bytes.Buffer
	s := &Service{
		ctx:   context.Background(),
		cfg:   Config{Store: host.cfg.Store, Conversations: host.cfg.Conversations, Logger: slog.New(slog.NewTextHandler(&logs, nil))},
		holds: make(map[seam.OpaqueID]holdState),
	}
	run := seam.DAGRunSummary{RunID: "missing-probe-run", State: seam.DAGStateRunning, Progress: &seam.DAGTaskCounts{Pending: 1}}
	s.holds[run.RunID] = holdState{first: time.Now().Add(-wedgedAfter), tries: 3, warned: true}
	// QueryDAG really returns a typed run_missing error. The failed read
	// is not evidence that the run cannot advance.
	for i := range 4 {
		s.holdRun(run, "source_reconcile", errors.New("source unavailable"), 0)
		want := 0
		if i >= 2 {
			want = 1
		}
		if count := strings.Count(logs.String(), "level=WARN"); count != want || strings.Contains(logs.String(), "level=ERROR") {
			t.Fatalf("after %d probes want %d WARN and no ERROR: %s", i+1, want, logs.String())
		}
	}
	if !strings.Contains(logs.String(), "cause.type=run_missing") {
		t.Fatalf("progress probe hid its real cause: %s", logs.String())
	}
	// A new readable summary shows nothing is left to move this run.
	run.Progress = &seam.DAGTaskCounts{}
	s.holdRun(run, "source_reconcile", errors.New("source unavailable"), 0)
	if got := logs.String(); strings.Count(got, "DAG progress probe recovered") != 1 || strings.Count(got, "level=ERROR") != 1 {
		t.Fatalf("want one recovery and the now-proven wedge: %s", got)
	}
}

func TestProgressProbeTimeArmIncludesWorkerReadAndResets(t *testing.T) {
	var out bytes.Buffer
	log := slog.New(slog.NewTextHandler(&out, nil))
	var streak progressProbeStreak
	first := time.Unix(0, 0)
	query := &progressProbeError{stage: "query_run", err: errors.New("unreadable DAG")}
	worker := &progressProbeError{stage: "read_worker_status", operation: "worker-operation", err: errors.New("unreadable worker")}
	streak.report(log, "run", first, query)
	streak.report(log, "run", first.Add(30*time.Second), worker)
	streak.report(log, "run", first.Add(time.Minute), worker)
	streak.report(log, "run", first.Add(2*time.Minute), nil)
	streak.report(log, "run", first.Add(3*time.Minute), nil)
	streak.report(log, "run", first.Add(4*time.Minute), worker)
	if n := strings.Count(out.String(), "level=WARN"); n != 1 {
		t.Fatalf("want one WARN across the two failure stages and none on the new first failure, got %d: %s", n, out.String())
	}
	for _, line := range strings.Split(out.String(), "\n") {
		if strings.Contains(line, "level=WARN") {
			requireFields(t, line, "probe_stage=read_worker_status", "operation_id=worker-operation", "unreadable worker", "consecutive_attempts=2", "outage_ms=30000")
		}
	}
	if n := strings.Count(out.String(), "DAG progress probe recovered"); n != 1 {
		t.Fatalf("want one recovery, got %d: %s", n, out.String())
	}
}
