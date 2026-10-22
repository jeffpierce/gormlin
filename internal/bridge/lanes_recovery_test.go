package bridge

import (
	"context"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Longer provider work does not occupy the short admission drainers, and a
// valid command is not rejected when several such requests are already active.
func TestRecoveryBacklogDoesNotOccupyAdmissionDrainers(t *testing.T) {
	lanes := NewLanes(LaneConfig{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	var started atomic.Int32
	const count = 12
	for i := 0; i < count; i++ {
		ok, rejection := lanes.SubmitRecovery(seam.LaneCommand, "blocked-provider", func(ctx context.Context) {
			started.Add(1)
			<-ctx.Done()
		})
		if !ok || rejection != nil {
			t.Fatalf("recovery %d refused: %v %v", i, ok, rejection)
		}
	}
	deadline := time.After(time.Second)
	for started.Load() < count {
		select {
		case <-deadline:
			t.Fatalf("recovery callbacks started %d/%d", started.Load(), count)
		case <-time.After(time.Millisecond):
		}
	}
	progress := make(chan struct{})
	if ok, rejection := lanes.Submit(seam.LaneCancel, "cancel", func(context.Context) { close(progress) }); !ok || rejection != nil {
		t.Fatalf("cancel admission: %v %v", ok, rejection)
	}
	select {
	case <-progress:
	case <-time.After(time.Second):
		t.Fatal("cancel lane blocked behind recovery work")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := lanes.Close(ctx); err != nil {
		t.Fatalf("Close did not settle canceled recovery work: %v", err)
	}
	if ok, rejection := lanes.SubmitRecovery(seam.LaneCancel, "after-close", func(context.Context) {}); ok || rejection == nil || rejection.Code != seam.RejectShuttingDown {
		t.Fatalf("post-close recovery admission: %v %v", ok, rejection)
	}
}
