package managedbroker

import (
	"fmt"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
)

// A burst larger than the participant's queue reaches its consumer whole and
// in order; the turn is not failed for arriving faster than it is read.
func TestBurstLargerThanParticipantQueueIsDeliveredInOrder(t *testing.T) {
	b := ownershipFixture()
	p := participantFixture(t, b, Spec{Kind: "dispatch", OperationID: "op", ThreadID: "thread"})
	p.turn, p.turnIssued = "turn", true
	burst := cap(p.events)*4 + 7
	b.owner.mu.Lock()
	for i := range burst {
		b.routeLocked(wireEvent(appserver.NotifItemStarted, fmt.Sprintf(`{"threadId":"thread","turnId":"turn","item":{"id":"%d"}}`, i)), false)
	}
	failed := p.failure
	b.owner.mu.Unlock()
	if failed != nil {
		t.Fatalf("burst failed the participant: %v", failed)
	}
	for i := range burst {
		select {
		case event := <-p.Notifications():
			want := fmt.Sprintf(`{"threadId":"thread","turnId":"turn","item":{"id":"%d"}}`, i)
			if string(event.Params) != want {
				t.Fatalf("event %d out of order: %s", i, event.Params)
			}
			event.Release()
		case <-time.After(5 * time.Second):
			t.Fatalf("event %d was not delivered", i)
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		b.owner.mu.Lock()
		idle := !p.draining && len(p.backlog) == 0 && p.failure == nil
		b.owner.mu.Unlock()
		if idle {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("backlog did not settle after the consumer caught up")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
