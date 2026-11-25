package dagcontrol

import (
	"context"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// No run is scanned or refreshed while the archived job index is still being read; the sweep starts when the wait
// returns, and every later sweep asks again.
func TestRunEvidenceSweepWaitsForTheArchivedJobIndex(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var scans, asks atomic.Int32
	release := make(chan struct{})
	scan := func(context.Context, int64, int) ([]seam.DAGRunSummary, bool, error) {
		scans.Add(1)
		return nil, false, nil
	}
	await := func(ctx context.Context) (int, int, error) {
		if asks.Add(1) == 1 {
			select {
			case <-release:
				return 11916, 0, nil
			case <-ctx.Done():
				return 11916, 11916, ctx.Err()
			}
		}
		return 0, 0, nil
	}
	wake := make(chan struct{}, 1)
	done := startRunEvidenceRefresh(ctx, scan, func(context.Context, seam.OpaqueID) (RunEvidenceOutcome, error) { return RunEvidenceOutcome{}, nil }, await,
		slog.New(slog.NewTextHandler(io.Discard, nil)), wake, nil)
	defer func() { cancel(); <-done }()
	time.Sleep(300 * time.Millisecond)
	if scans.Load() != 0 {
		t.Fatalf("the sweep scanned %d times while the archived job index was still being read", scans.Load())
	}
	close(release)
	waitUntil(t, "the sweep after the wait", func() bool { return scans.Load() == 1 })
	wake <- struct{}{}
	waitUntil(t, "a woken sweep asks again", func() bool { return scans.Load() == 2 && asks.Load() == 2 })
}

// Stopping the service while it waits ends the loop without a sweep.
func TestRunEvidenceWaitEndsWhenTheServiceStops(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var scans atomic.Int32
	await := func(ctx context.Context) (int, int, error) { <-ctx.Done(); return 5, 5, ctx.Err() }
	done := startRunEvidenceRefresh(ctx, func(context.Context, int64, int) ([]seam.DAGRunSummary, bool, error) {
		scans.Add(1)
		return nil, false, nil
	}, func(context.Context, seam.OpaqueID) (RunEvidenceOutcome, error) { return RunEvidenceOutcome{}, nil }, await, slog.New(slog.NewTextHandler(io.Discard, nil)), make(chan struct{}), nil)
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("the evidence loop did not stop while waiting")
	}
	if scans.Load() != 0 {
		t.Fatalf("scans = %d after stop", scans.Load())
	}
}
