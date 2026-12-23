package managedbroker

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"
)

type resourceCloseProbe struct {
	coordinator *Coordinator
	count       atomic.Int32
	mutexFree   atomic.Bool
}

func (p *resourceCloseProbe) Close() error {
	p.count.Add(1)
	// Another goroutine of the broker may hold it for a moment; only the closer
	// itself would never let go.
	for deadline := time.Now().Add(5 * time.Second); !p.coordinator.mu.TryLock(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			return errors.New("coordinator mutex held during resource close")
		}
	}
	p.mutexFree.Store(true)
	p.coordinator.mu.Unlock()
	return nil
}

func TestThreadResourceSurvivesParticipantAndClosesAtBrokerEnd(t *testing.T) {
	b := ownershipFixture()
	b.process = &managedprocess.Process{}
	b.done = make(chan struct{})
	b.eventsDone = make(chan struct{})
	close(b.eventsDone)
	b.lateQueue = make(chan lateUsage)
	b.lateDone = make(chan struct{})
	close(b.lateDone)
	b.lateCancel = func() {}
	b.lateSealed = true

	original := participantFixture(t, b, Spec{Kind: "dispatch", ThreadID: "native-thread"})
	sibling := participantFixture(t, b, Spec{Kind: "model-discovery"})
	resource := &resourceCloseProbe{coordinator: b.owner}
	if err := original.RetainThreadResource("native-thread", "mcp-client", resource); err != nil {
		t.Fatal(err)
	}
	if err := original.Close(); err != nil {
		t.Fatal(err)
	}
	if b.closing {
		t.Fatal("participant close ended broker while sibling remained active")
	}

	next := participantFixture(t, b, Spec{Kind: "dispatch", ThreadID: "native-thread"})
	got, ok, err := next.ThreadResource("native-thread", "mcp-client")
	if err != nil || !ok || got != resource {
		t.Fatalf("next participant did not find retained resource: ok=%v err=%v", ok, err)
	}
	if _, _, err = next.ThreadResource("other-native-thread", "mcp-client"); err == nil {
		t.Fatal("resource lookup crossed native thread identity")
	}

	otherGeneration := ownershipFixture()
	otherGeneration.process = &managedprocess.Process{}
	other := participantFixture(t, otherGeneration, Spec{Kind: "dispatch", ThreadID: "native-thread"})
	if _, ok, err = other.ThreadResource("native-thread", "mcp-client"); err != nil || ok {
		t.Fatalf("resource crossed broker generation: ok=%v err=%v", ok, err)
	}

	if err = next.Close(); err != nil {
		t.Fatal(err)
	}
	// This fixture has no launched process; the lifecycle still exercises the
	// final broker participant closing its retained resource.
	b.owner.mu.Lock()
	b.process = nil
	b.owner.mu.Unlock()
	if err = sibling.Close(); err != nil {
		t.Fatal(err)
	}
	if resource.count.Load() != 1 || !resource.mutexFree.Load() {
		t.Fatalf("resource close count=%d, coordinator mutex free=%v", resource.count.Load(), resource.mutexFree.Load())
	}
}
