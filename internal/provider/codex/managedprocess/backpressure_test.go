package managedprocess

import (
	"encoding/json"
	"log/slog"
	"testing"
	"time"
)

// A burst larger than the queue is delivered whole once a consumer reads; the
// process is not failed for it.
func TestBurstLargerThanQueueWaitsForConsumer(t *testing.T) {
	p := &Process{events: make(chan Event, 2), failed: make(chan struct{}), stopping: make(chan struct{}), log: slog.Default()}
	events := p.Notifications()
	const burst = 500
	sent := make(chan bool, 1)
	go func() {
		ok := true
		for range burst {
			ok = ok && p.enqueue("item/commandExecution/outputDelta", json.RawMessage(`{"delta":"x"}`), false)
		}
		sent <- ok
	}()
	time.Sleep(20 * time.Millisecond) // the reader is now waiting on a full queue
	for range burst {
		select {
		case event := <-events:
			event.Release()
		case <-time.After(5 * time.Second):
			t.Fatal("a queued event was not delivered")
		}
	}
	if ok := <-sent; !ok || p.Failure() != nil {
		t.Fatalf("burst failed the process: accepted=%v failure=%v", ok, p.Failure())
	}
	p.eventMu.Lock()
	held := p.eventBytes
	p.eventMu.Unlock()
	if held != 0 {
		t.Fatalf("delivered events kept their bytes: %d", held)
	}
}

// Closing the process releases a reader that is waiting on a full queue.
func TestWaitingReaderIsReleasedWhenProcessStops(t *testing.T) {
	p := &Process{events: make(chan Event, 1), failed: make(chan struct{}), stopping: make(chan struct{}), log: slog.Default()}
	p.Notifications()
	if !p.enqueue("item/started", json.RawMessage(`{}`), false) {
		t.Fatal("could not fill the queue")
	}
	result := make(chan bool, 1)
	go func() { result <- p.enqueue("item/started", json.RawMessage(`{}`), false) }()
	time.Sleep(20 * time.Millisecond)
	close(p.stopping)
	select {
	case accepted := <-result:
		if accepted || p.Failure() != nil {
			t.Fatalf("stopped reader: accepted=%v failure=%v", accepted, p.Failure())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the waiting reader was not released")
	}
	queued := <-p.events
	queued.Release()
}
