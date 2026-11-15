package dag

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A booked original owns its exact target across peer Stores. A capacity
// refusal must happen before provisioning, without consuming an extra use.
func TestPreparedAdmissionSlotCapacityAndDrain(t *testing.T) {
	s, peer, _, _ := cancelActionFixture(t)
	ctx := context.Background()
	var actions []*preparedAdmissionAction
	for i := 0; i < maxPreparedAdmissionsPerRoot; i++ {
		task := fmt.Sprintf("task-%d", i)
		a, err := s.beginPreparedAdmission(ctx, "run", seam.OpaqueID(task), seam.OpaqueID("attempt-"+task), seam.OpaqueID("command-"+task))
		if err != nil {
			t.Fatal(err)
		}
		actions = append(actions, a)
	}
	t.Cleanup(func() {
		for _, a := range actions {
			a.finish()
		}
	})
	if _, err := peer.beginPreparedAdmission(ctx, "run", "task-0", "other", "other"); !admissionNeedsReconciliation(err) {
		t.Fatalf("peer acquired original task: %v", err)
	}
	if _, err := peer.beginPreparedAdmission(ctx, "run", "extra", "attempt-extra", "command-extra"); !admissionNeedsReconciliation(err) {
		t.Fatalf("capacity did not refuse before effect: %v", err)
	}
	done := s.BeginAdmissionDrain()
	select {
	case <-done:
		t.Fatal("drain finished before original uses")
	default:
	}
	for _, a := range actions {
		a.finish()
	}
	actions = nil
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("released uses did not drain")
	}
}

func TestPreparedAdmissionEnteredPanicRetainsOriginalUse(t *testing.T) {
	s, peer, _, _ := cancelActionFixture(t)
	ctx := context.Background()
	a, err := s.beginPreparedAdmission(ctx, "run", "task", "attempt", "command")
	if err != nil {
		t.Fatal(err)
	}
	func() {
		defer func() {
			if got := recover(); got != "entered panic" {
				t.Fatalf("panic changed: %v", got)
			}
		}()
		defer a.finish()
		a.enter()
		panic("entered panic")
	}()
	if _, ok := s.preparedAdmissionEvidence(ctx, "run", "task", "attempt", "command"); ok {
		t.Fatal("interrupted admission falsely reported a selected failure")
	}
	if _, err = peer.beginPreparedAdmission(ctx, "run", "task", "new-attempt", "new-command"); !admissionNeedsReconciliation(err) {
		t.Fatalf("interrupted original did not retain ownership: %v", err)
	}
	done := s.BeginAdmissionDrain()
	select {
	case <-done:
		t.Fatal("interrupted original use was discarded")
	default:
	}
	// The fixture alone releases this deliberately unresolved action; this is
	// not a production settlement or retry path.
	preparedAdmissions.Lock()
	delete(preparedAdmissions.items, a.key)
	preparedAdmissions.Unlock()
	a.use.finish()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("fixture cleanup did not release original use")
	}
}
