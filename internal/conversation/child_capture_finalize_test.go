package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
)

// This isolates the revision/claim join. It does not claim that a job write was
// durably synced; the actual owner reconciliation tests cover that separately.
func TestPendingCaptureProjectionRejectsStaleRevisionAndLease(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	st, err := s.children()
	if err != nil {
		t.Fatal(err)
	}
	root, err := s.childCapturePendingRoot()
	if err != nil {
		t.Fatal(err)
	}
	producer, command, observation, old, next := pendingCaptureFixture("finalize")
	lease, err := reservePendingChildCapture(root, producer, command, observation, old, next, true)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := lease.snapshot()
	if err != nil {
		t.Fatal(err)
	}
	pin, err := h.Jobs.BeginFinalization(old.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.Write(old); err != nil {
		pin.Close()
		t.Fatal(err)
	}
	if _, err = projectVerifiedPendingCapture(ctx, st, lease, snapshot, pin); err == nil {
		pin.Close()
		t.Fatal("changed job revision was finalized")
	}
	pin.Close()
	st.mu.Lock()
	_, projected := st.results[observation.ResultID]
	st.mu.Unlock()
	if projected || checkPendingChildCaptureOrigin(root, command.ChildWorkOriginID) == nil {
		t.Fatal("failed revision check published or cleared pending identity")
	}
	lease.release()
	current, found, err := claimPendingChildCapture(ctx, root, producer, command)
	if err != nil || !found {
		t.Fatalf("claim: %v %v", found, err)
	}
	defer current.release()
	pin, err = h.Jobs.BeginFinalization(old.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = projectVerifiedPendingCapture(ctx, st, lease, snapshot, pin); err == nil {
		pin.Close()
		t.Fatal("stale claimant finalized newer lease")
	}
	if _, err = projectVerifiedPendingCapture(ctx, st, current, snapshot, pin); err != nil {
		pin.Close()
		t.Fatal(err)
	}
	pin.Close()
	st.mu.Lock()
	result, projected := st.results[observation.ResultID]
	st.mu.Unlock()
	if !projected || result.ReceiptID != observation.ReceiptID || checkPendingChildCaptureOrigin(root, command.ChildWorkOriginID) != nil {
		t.Fatal("exact current claim was not projected and released")
	}
}
