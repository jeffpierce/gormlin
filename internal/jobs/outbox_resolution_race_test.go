package jobs

import (
	"context"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// lockedHeldInbox dedupes by inbox item id, like the real inbox, and is safe
// for concurrent callers.
type lockedHeldInbox struct {
	mu   sync.Mutex
	seen map[seam.OpaqueID]seam.InboxItem
}

func (i *lockedHeldInbox) DeliverHeldJobResult(_ context.Context, _ seam.JobResultOutboxRecord, id seam.OpaqueID) (seam.InboxItem, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if item, ok := i.seen[id]; ok {
		return item, nil
	}
	item := seam.InboxItem{ItemID: id, Origin: seam.InboxOriginWake}
	i.seen[id] = item
	return item, nil
}

func (i *lockedHeldInbox) distinct() int {
	i.mu.Lock()
	defer i.mu.Unlock()
	return len(i.seen)
}

// held_review B1: concurrent Deliver clicks (two windows, or a window and an
// agent) must queue exactly one inbox item, not one per caller.
func TestConcurrentHeldResultDeliverQueuesOneInboxItem(t *testing.T) {
	for round := 0; round < 20; round++ {
		f := newHeldFixture(t)
		inbox := &lockedHeldInbox{seen: make(map[seam.OpaqueID]seam.InboxItem)}
		f.store.SetJobResultResolutionDependencies(f.reader, inbox)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for caller := 0; caller < 4; caller++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				_, _ = f.store.ResolveHeldJobResult(context.Background(), resolveCommand(f.resultID, seam.JobResultChoiceDeliver))
			}()
		}
		close(start)
		wg.Wait()
		if got := inbox.distinct(); got != 1 {
			t.Fatalf("round %d: %d distinct inbox items queued, want 1", round, got)
		}
	}
}

func setHeldReason(t *testing.T, f heldFixture, reason string) {
	t.Helper()
	row, err := f.store.resultByID(context.Background(), f.resultID)
	if err != nil {
		t.Fatal(err)
	}
	row.Delivery.ReasonCode = reason
	if err := f.store.save(row); err != nil {
		t.Fatal(err)
	}
}

// held_review B2: a hold the host will still retry is not settled by the
// parent-ended sweep, is not listed for the operator, and refuses a manual
// resolution instead of racing the retry.
func TestRetryableHoldIsNotSettledListedOrResolved(t *testing.T) {
	ctx := context.Background()
	f := newHeldFixture(t)
	setHeldReason(t, f, "job_result_wake_unavailable")
	f.reader.status = seam.JobResultParentStatus{State: seam.JobResultParentEnded, EvidenceSource: "test_parent_end"}
	settled, err := f.store.SettleEndedHeldJobResults(ctx)
	if err != nil || settled != 0 {
		t.Fatalf("settled=%d err=%v; a retryable hold must not be settled", settled, err)
	}
	row, err := f.store.resultByID(ctx, f.resultID)
	if err != nil || row.Delivery.State != seam.JobResultHeld {
		t.Fatalf("retryable hold changed: %+v err=%v", row.Delivery, err)
	}
	list, err := f.store.ListHeldJobResults(ctx, "principal", "machine")
	if err != nil || len(list.Results) != 0 {
		t.Fatalf("retryable hold listed for the operator: %+v err=%v", list.Results, err)
	}
	if _, err := f.store.ResolveHeldJobResult(ctx, resolveCommand(f.resultID, seam.JobResultChoiceDismiss)); err == nil {
		t.Fatal("manual dismiss of a retryable hold was accepted")
	}
}

// held_review B3: an unreadable parent status does not block a manual
// delivery; the operator decides and the duplicate risk is already accepted.
func TestHeldResultDeliverWorksWhenParentStatusUnreadable(t *testing.T) {
	ctx := context.Background()
	f := newHeldFixture(t)
	f.reader.status = seam.JobResultParentStatus{State: seam.JobResultParentUnreadable, Cause: "test_unreadable"}
	reply, err := f.store.ResolveHeldJobResult(ctx, resolveCommand(f.resultID, seam.JobResultChoiceDeliver))
	if err != nil || reply.Disposition != "resolved" || f.inbox.wakes != 1 {
		t.Fatalf("deliver with unreadable parent reply=%+v err=%v wakes=%d", reply, err, f.inbox.wakes)
	}
}
