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
