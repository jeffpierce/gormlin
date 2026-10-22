package managedbroker

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"
)

func TestLateUsageKeepsOriginalObserverAfterNewOwner(t *testing.T) {
	b := ownershipFixture()
	b.startLateUsageLocked()
	var observed atomic.Int32
	p := participantFixture(t, b, Spec{Kind: "dispatch", OperationID: "original", ThreadID: "thread", ObserveLateUsage: func(ctx context.Context, event managedprocess.Event) error {
		// Acquiring the coordinator lock inside the callback would deadlock a
		// callback incorrectly invoked on the reader's routing critical section.
		b.owner.mu.Lock()
		b.owner.mu.Unlock()
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > lateUsageCallTimeout {
			return errors.New("observer context unbounded")
		}
		var ids eventIdentity
		if err := json.Unmarshal(event.Params, &ids); err != nil || ids.TurnID != "old" {
			return errors.New("wrong original turn")
		}
		observed.Add(1)
		return nil
	}})
	p.turn, p.turnIssued = "old", true
	b.owner.mu.Lock()
	b.routeLocked(wireEvent(appserver.NotifTurnCompleted, `{"threadId":"thread","turn":{"id":"old","status":"completed"}}`), false)
	// An event arriving after terminal but before Close bypasses the finished
	// stream, which can no longer promise to consume another usage notification.
	b.routeLocked(wireEvent(appserver.NotifTokenUsage, `{"threadId":"thread","turnId":"old","tokenUsage":{}}`), false)
	p.finishLocked()
	next := participantFixture(t, b, Spec{Kind: "dispatch", ThreadID: "thread"})
	b.routeLocked(wireEvent(appserver.NotifTokenUsage, `{"threadId":"thread","turnId":"old","tokenUsage":{}}`), false)
	b.owner.mu.Unlock()
	b.drainLateUsage(true)
	<-b.lateDone
	if observed.Load() != 2 || len(next.events) != 0 || b.lateErr != nil {
		t.Fatal("late original usage lost, misrouted, or failed")
	}
}

func TestLateUsageFailureRetainedAndQueueBounded(t *testing.T) {
	b := ownershipFixture()
	b.startLateUsageLocked()
	saved := &lateOwner{operation: "original", key: turnKey{"thread", "turn"}, observe: func(context.Context, managedprocess.Event) error { return errors.New("persistence failed") }}
	b.owner.mu.Lock()
	b.enqueueLateUsageLocked(saved, wireEvent(appserver.NotifTokenUsage, `{"threadId":"thread","turnId":"turn"}`))
	b.owner.mu.Unlock()
	b.drainLateUsage(true)
	<-b.lateDone
	if saved.err == nil || b.lateErr == nil || b.latePending != 0 {
		t.Fatal("original-attempt persistence failure disappeared")
	}

	// No worker is started in this bounded-admission check; every available
	// slot is occupied and the next notification must receive a failure receipt.
	full := ownershipFixture()
	full.lateQueue = make(chan lateUsage, 128)
	another := &lateOwner{observe: func(context.Context, managedprocess.Event) error { return nil }}
	for i := 0; i < 129; i++ {
		full.enqueueLateUsageLocked(another, wireEvent(appserver.NotifTokenUsage, `{}`))
	}
	if full.latePending != 128 || len(full.lateQueue) != 128 || another.err == nil {
		t.Fatal("late-usage capacity was not bounded or failure was hidden")
	}
}
