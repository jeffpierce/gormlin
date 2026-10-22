package bridge

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestLanesAcceptBacklogAndKeepControlLanesLive(t *testing.T) {
	lanes := NewLanes(LaneConfig{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer lanes.Close(context.Background())
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseBlocker := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseBlocker()
	started := make(chan struct{}, 1)
	if ok, rejection := lanes.Submit(seam.LaneCommand, "blocker", func(context.Context) {
		started <- struct{}{}
		<-release
	}); !ok || rejection != nil {
		t.Fatalf("blocking command admission: %v %v", ok, rejection)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("command drainer did not start")
	}
	const backlog = 64
	for i := 0; i < backlog; i++ {
		if ok, rejection := lanes.Submit(seam.LaneCommand, fmt.Sprintf("cmd-%d", i), func(context.Context) {}); !ok || rejection != nil {
			t.Fatalf("valid command %d refused: %v %v", i, ok, rejection)
		}
	}
	if depth := lanes.Depths()[seam.LaneCommand]; depth.Depth != backlog || depth.Bound != 0 {
		t.Fatalf("expected observed unbounded backlog %d/0, got %+v", backlog, depth)
	}

	for _, lane := range []seam.AdmissionLane{seam.LaneCancel, seam.LaneDiagnostic} {
		ran := make(chan struct{}, 1)
		if ok, rejection := lanes.Submit(lane, string(lane), func(context.Context) { ran <- struct{}{} }); !ok || rejection != nil {
			t.Fatalf("%s admission while command blocked: %v %v", lane, ok, rejection)
		}
		select {
		case <-ran:
		case <-time.After(time.Second):
			t.Fatalf("%s did not run while command lane was blocked", lane)
		}
	}

	if ok, rejection := lanes.Submit(seam.AdmissionLane("bogus"), "bad", func(context.Context) {}); ok || rejection == nil || rejection.Code != seam.RejectInvalidTarget {
		t.Fatalf("invalid lane was not rejected: %v %v", ok, rejection)
	}
	releaseBlocker()
	deadline := time.After(2 * time.Second)
	for lanes.Depths()[seam.LaneCommand].Depth != 0 {
		select {
		case <-deadline:
			t.Fatal("command backlog did not drain")
		case <-time.After(time.Millisecond):
		}
	}
}

func TestCloseSettlesEveryAdmittedCallback(t *testing.T) {
	lanes := NewLanes(LaneConfig{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer lanes.Close(context.Background())
	var settled atomic.Int32
	const count = 40
	for i := 0; i < count; i++ {
		if ok, rejection := lanes.Submit(seam.LaneCommand, fmt.Sprintf("pending-%d", i), func(ctx context.Context) {
			<-ctx.Done()
			settled.Add(1)
		}); !ok || rejection != nil {
			t.Fatalf("admission %d: %v %v", i, ok, rejection)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := lanes.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := settled.Load(); got != count {
		t.Fatalf("Close returned before all admitted callbacks settled: got %d want %d", got, count)
	}
	if ok, rejection := lanes.Submit(seam.LaneCommand, "after-close", func(context.Context) {}); ok || rejection == nil || rejection.Code != seam.RejectShuttingDown {
		t.Fatalf("post-close admission: %v %v", ok, rejection)
	}
}
