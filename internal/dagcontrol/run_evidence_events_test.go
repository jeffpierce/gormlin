package dagcontrol

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRunEvidenceDeadlineIsNotWarnedAgainBySweep(t *testing.T) {
	var logs bytes.Buffer
	r := &runEvidenceRefresh{ctx: context.Background(), log: slog.New(slog.NewTextHandler(&logs, nil)),
		refresh: func(context.Context, seam.OpaqueID) (RunEvidenceOutcome, error) {
			return RunEvidenceOutcome{}, context.DeadlineExceeded
		}}
	if r.observe(context.Background(), "run-1") {
		t.Fatal("expired refresh was reported complete")
	}
	if strings.Contains(logs.String(), "level=WARN") {
		t.Fatalf("the sweep added a duplicate WARN for the pass deadline:\n%s", logs.String())
	}
}

func TestSweepAggregatesDeadlineOutageAcrossRunsAndRecovers(t *testing.T) {
	var logs bytes.Buffer
	var expire atomic.Bool
	expire.Store(true)
	runs := []seam.DAGRunSummary{{RunID: "run-1", Sequence: 1, State: "running"}, {RunID: "run-2", Sequence: 2, State: "running"}}
	r := &runEvidenceRefresh{ctx: context.Background(), log: slog.New(slog.NewTextHandler(&logs, nil)), woken: "catch_up",
		scan: func(context.Context, int64, int) ([]seam.DAGRunSummary, bool, error) { return runs, false, nil },
		refresh: func(context.Context, seam.OpaqueID) (RunEvidenceOutcome, error) {
			if expire.Load() {
				return RunEvidenceOutcome{JobsNotReached: 4}, context.DeadlineExceeded
			}
			return RunEvidenceOutcome{}, nil
		}}
	for pass := 0; pass < 3; pass++ {
		if r.sweep() {
			t.Fatalf("pass %d with expired run deadlines reported complete", pass+1)
		}
	}
	text := logs.String()
	if got := strings.Count(text, `msg="run evidence sweep incomplete"`); got != 3 {
		t.Fatalf("got %d sweep receipts for 3 incomplete sweeps:\n%s", got, text)
	}
	if got := strings.Count(text, `level=WARN msg="run evidence sweep incomplete"`); got != 1 {
		t.Fatalf("got %d outage WARNs, want one:\n%s", got, text)
	}
	if !strings.Contains(text, "runs_stopped=2") || !strings.Contains(text, "jobs_not_reached=8") || !strings.Contains(text, "per_run_deadline_ms=10000") || strings.Contains(text, "runs_not_reached=") {
		t.Fatalf("aggregate receipt lacks pass-wide counts or deadline:\n%s", text)
	}
	expire.Store(false)
	if !r.sweep() {
		t.Fatal("completed pass reported incomplete")
	}
	if got := strings.Count(logs.String(), `msg="run evidence sweep recovered"`); got != 1 {
		t.Fatalf("got %d recovery INFOs, want one:\n%s", got, logs.String())
	}
}

func TestRunEvidenceDeadlineStreakResetsOnClearSweepAndCauseChange(t *testing.T) {
	var logs bytes.Buffer
	r := &runEvidenceRefresh{ctx: context.Background(), log: slog.New(slog.NewTextHandler(&logs, nil)), woken: "change"}
	emitStop := func(cause string) {
		r.tally = sweepTally{stoppedRuns: 1, stopCause: cause}
		r.logSweep(time.Now())
	}
	emitClear := func(complete bool) {
		r.tally = sweepTally{complete: complete}
		r.logSweep(time.Now())
	}
	emitStop("context deadline exceeded")
	emitStop("context deadline exceeded")
	if r.stopSweeps != 2 {
		t.Fatalf("same-cause consecutive stops = %d, want 2", r.stopSweeps)
	}
	emitStop("disk deadline exceeded")
	if r.stopSweeps != 1 || r.stopWarned {
		t.Fatalf("cause change did not start a fresh outage: streak=%d warned=%v", r.stopSweeps, r.stopWarned)
	}
	emitClear(false)
	if r.stopSweeps != 0 || r.stopWarned {
		t.Fatalf("a sweep with no deadline stops left escalation armed: streak=%d warned=%v", r.stopSweeps, r.stopWarned)
	}
	for i := 0; i < 2; i++ {
		emitStop("disk deadline exceeded")
	}
	if r.stopWarned {
		t.Fatal("deadline outage escalated before three consecutive stopped sweeps")
	}
	emitStop("disk deadline exceeded")
	if !r.stopWarned || strings.Count(logs.String(), `level=WARN msg="run evidence sweep incomplete"`) != 1 {
		t.Fatalf("three consecutive stops did not emit exactly one WARN:\n%s", logs.String())
	}
	emitClear(true)
	if r.stopSweeps != 0 || r.stopWarned || strings.Count(logs.String(), `msg="run evidence sweep recovered"`) != 1 {
		t.Fatalf("completed clear sweep did not recover/reset the outage:\n%s", logs.String())
	}
}

func TestSweepReportsUnknownJobCountAsUnknown(t *testing.T) {
	var logs bytes.Buffer
	r := &runEvidenceRefresh{ctx: context.Background(), log: slog.New(slog.NewTextHandler(&logs, nil)), woken: "catch_up",
		scan: func(context.Context, int64, int) ([]seam.DAGRunSummary, bool, error) {
			return []seam.DAGRunSummary{{RunID: "run-1", Sequence: 1}}, false, nil
		},
		refresh: func(context.Context, seam.OpaqueID) (RunEvidenceOutcome, error) {
			return RunEvidenceOutcome{JobsNotReached: -1}, context.DeadlineExceeded
		}}
	if r.sweep() {
		t.Fatal("deadline-stopped run was reported complete")
	}
	text := logs.String()
	if !strings.Contains(text, "jobs_not_reached=-1") || !strings.Contains(text, "jobs_not_reached_known=false") {
		t.Fatalf("interrupted job enumeration was reported as a known count:\n%s", text)
	}
}

func TestShutdownCancellationHasNoTimeoutReceiptOrRetryClaim(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var logs bytes.Buffer
	r := &runEvidenceRefresh{ctx: ctx, log: slog.New(slog.NewTextHandler(&logs, nil)), woken: "change",
		scan: func(context.Context, int64, int) ([]seam.DAGRunSummary, bool, error) { return nil, false, nil }}
	if !r.sweep() {
		t.Fatal("shutdown cancellation was treated as a retryable timeout")
	}
	if strings.Contains(logs.String(), "run evidence sweep incomplete") || strings.Contains(logs.String(), "next evidence sweep") {
		t.Fatalf("shutdown cancellation promised a retry or emitted an outage receipt:\n%s", logs.String())
	}
}

// The evidence refresh sweeps once when the host is ready and then only when woken: an idle application scans
// no run. A change wakes a sweep promptly. A refresh that failed is retried at its backoff with no other event.
func TestRunEvidenceRefreshIsIdleUntilARunMoves(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var scans, refreshes atomic.Int32
	var failNext atomic.Bool
	scan := func(context.Context, int64, int) ([]seam.DAGRunSummary, bool, error) {
		scans.Add(1)
		return []seam.DAGRunSummary{{RunID: "run-1", Sequence: 1, State: "running", Revision: 1}}, false, nil
	}
	refresh := func(context.Context, seam.OpaqueID) (RunEvidenceOutcome, error) {
		refreshes.Add(1)
		if failNext.Swap(false) {
			return RunEvidenceOutcome{}, errors.New("synthetic transcript read failure")
		}
		return RunEvidenceOutcome{}, nil
	}
	wake := make(chan struct{}, 1)
	done := startRunEvidenceRefresh(ctx, scan, refresh, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), wake, nil)
	defer func() { cancel(); <-done }()
	waitUntil(t, "the catch-up sweep", func() bool { return scans.Load() == 1 && refreshes.Load() == 1 })
	time.Sleep(400 * time.Millisecond)
	if got := scans.Load(); got != 1 {
		t.Fatalf("an idle evidence refresh scanned %d more times", got-1)
	}
	wake <- struct{}{}
	waitUntil(t, "a sweep for the change", func() bool { return scans.Load() == 2 })
	failNext.Store(true)
	failedAt := time.Now()
	wake <- struct{}{}
	waitUntil(t, "the failed sweep", func() bool { return scans.Load() == 3 })
	waitUntil(t, "the retry of the failed refresh", func() bool { return scans.Load() == 4 })
	if waited := time.Since(failedAt); waited < 800*time.Millisecond {
		t.Fatalf("the failed refresh was retried after %v; its backoff is a second", waited)
	}
	time.Sleep(300 * time.Millisecond)
	if got := scans.Load(); got != 4 {
		t.Fatalf("a refresh that recovered kept sweeping: %d more scans", got-4)
	}
}
