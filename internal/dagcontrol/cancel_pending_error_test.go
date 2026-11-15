package dagcontrol

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCancelControllerStopErrorRemainsUnknown(t *testing.T) {
	s, _, work, observer := cancelControllerFixture(t, false)
	work.WorkOriginID = seam.NewOpaqueID() // No assignment exists for this exact origin.
	if err := s.cancelOne(context.Background(), work); err == nil {
		t.Fatal("missing child assignment unexpectedly stopped")
	}
	for i := 0; i < 3; i++ {
		s.runPendingCancel()
	}
	if err := s.cancelOne(context.Background(), work); err == nil {
		t.Fatal("the failed original Stop was reported complete")
	}
	action, err := s.cfg.Store.BeginCancelAction(context.Background(), work)
	if err != nil {
		t.Fatal(err)
	}
	defer action.ReleaseClaim()
	snapshot, err := action.Snapshot()
	if err != nil || snapshot.Work != work || snapshot.Phase != dag.CancelActionStopEntered {
		t.Fatalf("original error action = %+v, %v", snapshot, err)
	}
	if got := observer.stops.Load(); got != 0 {
		t.Fatalf("missing assignment produced %d Stop receipts", got)
	}
}
