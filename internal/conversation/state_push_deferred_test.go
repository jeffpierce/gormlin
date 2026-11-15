package conversation

import (
	"context"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type deferredReentrySink struct {
	mu     sync.Mutex
	events []string
	owner  *sync.Mutex
	locked bool
}

func (s *deferredReentrySink) Changed(topic seam.StateTopic, scope string, _ int64) {
	if s.owner != nil {
		if !s.owner.TryLock() {
			s.mu.Lock()
			s.locked = true
			s.mu.Unlock()
		} else {
			s.owner.Unlock()
		}
	}
	s.mu.Lock()
	s.events = append(s.events, string(topic)+"/"+scope)
	s.mu.Unlock()
}
func TestLocalDeferredStateScopeLifetime(t *testing.T) {
	old := stateSink.Load()
	defer stateSink.Store(old)
	var owner sync.Mutex
	sink := &deferredReentrySink{owner: &owner}
	(&Store{}).SetStateChangeSink(sink)
	outer, finishOuter := stateNotificationScope(context.Background())
	child, finishChild := stateNotificationScope(outer)
	owner.Lock()
	notifyStateContext(child, seam.StateTopicConversationInbox, "nested", 0)
	finishOuter()
	sink.mu.Lock()
	before := len(sink.events)
	sink.mu.Unlock()
	if before != 0 {
		owner.Unlock()
		t.Fatalf("flushed with nested owner active: %d", before)
	}
	owner.Unlock()
	finishChild()
	owner.Lock()
	retained, finishRetained := stateNotificationScope(outer)
	notifyStateContext(retained, seam.StateTopicConversationInbox, "late", 0)
	owner.Unlock()
	finishRetained()
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if sink.locked || len(sink.events) != 2 {
		t.Fatalf("locked=%v events=%v", sink.locked, sink.events)
	}
}

func TestLocalDeferredScopeLateJoinWaitsForOwner(t *testing.T) {
	old := stateSink.Load()
	defer stateSink.Store(old)
	var owner sync.Mutex
	sink := &deferredReentrySink{owner: &owner}
	(&Store{}).SetStateChangeSink(sink)
	outer, finishOuter := stateNotificationScope(context.Background())
	child, finishChild := stateNotificationScope(outer)
	owner.Lock()
	notifyStateContext(child, seam.StateTopicConversationInbox, "child", 0)
	finishOuter()
	late, finishLate := stateNotificationScope(outer)
	notifyStateContext(late, seam.StateTopicConversationInbox, "late", 0)
	finishLate()
	sink.mu.Lock()
	before := len(sink.events)
	sink.mu.Unlock()
	if before != 0 {
		owner.Unlock()
		t.Fatalf("late scope flushed while child owner was locked: %d", before)
	}
	owner.Unlock()
	finishChild()
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if sink.locked || len(sink.events) != 2 {
		t.Fatalf("locked=%v events=%v", sink.locked, sink.events)
	}
}
func TestLocalDeferredStateScopeFlushRace(t *testing.T) {
	old := stateSink.Load()
	defer stateSink.Store(old)
	sink := &deferredReentrySink{}
	(&Store{}).SetStateChangeSink(sink)
	outer, finish := stateNotificationScope(context.Background())
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 128; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			ctx, done := stateNotificationScope(outer)
			notifyStateContext(ctx, seam.StateTopicConversationInbox, "race", 0)
			done()
		}()
	}
	close(start)
	finish()
	wg.Wait()
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if len(sink.events) != 128 {
		t.Fatalf("notifications lost: %d", len(sink.events))
	}
}
