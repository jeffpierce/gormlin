package bridge

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func newQuietLanes() *Lanes { return NewLanes(slog.New(slog.NewTextHandler(io.Discard, nil))) }

func ran(t *testing.T, what string, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatalf("%s did not run while another key was blocked", what)
	}
}

// A slow request for conversation X delays neither a send for conversation Y,
// nor a stop, nor a read, nor a goal command for another goal.
func TestASlowKeyDelaysNoOtherKeyAndNoControlPress(t *testing.T) {
	l := newQuietLanes()
	defer l.Close(context.Background())
	release := make(chan struct{})
	entered := make(chan struct{})
	if ok, _ := l.dispatch(seam.LaneCommand, ConversationKey("X"), "slow-x", func(context.Context) { close(entered); <-release }, false, nil); !ok {
		t.Fatal("X refused")
	}
	<-entered
	defer close(release)
	cases := map[string]struct {
		lane seam.AdmissionLane
		key  string
	}{
		"send for Y":      {seam.LaneCommand, ConversationKey("Y")},
		"goal command g1": {seam.LaneCommand, GoalKey("g1")},
		"dag retry run r": {seam.LaneCommand, RunKey("r")},
		"stop (no key)":   {seam.LaneCancel, ""},
		"read (no key)":   {seam.LaneDiagnostic, ""},
	}
	for name, c := range cases {
		done := make(chan struct{})
		if ok, rej := l.dispatch(c.lane, c.key, "corr-"+name, func(context.Context) { close(done) }, false, nil); !ok {
			t.Fatalf("%s refused: %v", name, rej)
		}
		ran(t, name, done)
	}
	if depth := l.Depths()[seam.LaneCommand].Depth; depth != 0 {
		t.Fatalf("nothing should be queued behind X, got depth %d", depth)
	}
}

// Two sends for X stay in the order submitted, however many are queued, and
// the key's queue is gone once it drains.
func TestSameKeyStaysOrderedAndTheQueueGoesWhenEmpty(t *testing.T) {
	l := newQuietLanes()
	defer l.Close(context.Background())
	key := ConversationKey("X")
	release, entered := make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	var order []int
	record := func(i int) func(context.Context) {
		return func(context.Context) { mu.Lock(); order = append(order, i); mu.Unlock() }
	}
	l.dispatch(seam.LaneCommand, key, "first", func(context.Context) { close(entered); <-release; record(0)(nil) }, false, nil)
	<-entered
	const n = 25
	last := make(chan struct{})
	for i := 1; i <= n; i++ {
		i := i
		l.dispatch(seam.LaneCommand, key, fmt.Sprintf("send-%d", i), func(ctx context.Context) {
			record(i)(ctx)
			if i == n {
				close(last)
			}
		}, false, nil)
	}
	if depth := l.Depths()[seam.LaneCommand].Depth; depth != n {
		t.Fatalf("depth = %d, want %d queued behind the first", depth, n)
	}
	close(release)
	ran(t, "last send", last)
	mu.Lock()
	defer mu.Unlock()
	for i, got := range order {
		if got != i {
			t.Fatalf("order = %v, want 0..%d ascending", order, n)
		}
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		l.mu.Lock()
		left := len(l.keys)
		l.mu.Unlock()
		if left == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d key queues still held after the work drained", left)
		}
		time.Sleep(time.Millisecond)
	}
}

// Goal commands for different goals run in parallel; for one goal they wait.
func TestGoalCommandsForDifferentGoalsRunInParallel(t *testing.T) {
	l := newQuietLanes()
	defer l.Close(context.Background())
	var inside sync.WaitGroup
	inside.Add(3)
	release := make(chan struct{})
	defer close(release)
	for i := 0; i < 3; i++ {
		l.dispatch(seam.LaneCommand, GoalKey(seam.OpaqueID(fmt.Sprintf("goal-%d", i))), fmt.Sprintf("g%d", i), func(context.Context) {
			inside.Done()
			<-release
		}, false, nil)
	}
	all := make(chan struct{})
	go func() { inside.Wait(); close(all) }()
	ran(t, "three goals together", all)
}

// Shutdown rejects new work, keyed or not, and settles queued keyed work with
// the cancelled context so each owner can reply.
func TestShutdownRejectsNewWorkAndSettlesQueuedKeyedWork(t *testing.T) {
	l := newQuietLanes()
	key := ConversationKey("X")
	started := make(chan struct{})
	var cancelled sync.WaitGroup
	cancelled.Add(3)
	l.dispatch(seam.LaneCommand, key, "running", func(ctx context.Context) { close(started); <-ctx.Done(); cancelled.Done() }, false, nil)
	<-started
	for i := 0; i < 2; i++ {
		l.dispatch(seam.LaneCommand, key, fmt.Sprintf("queued-%d", i), func(ctx context.Context) { <-ctx.Done(); cancelled.Done() }, false, nil)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := l.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	cancelled.Wait()
	for _, key := range []string{key, "", GoalKey("g")} {
		if ok, rej := l.dispatch(seam.LaneCommand, key, "after-close", func(context.Context) {}, false, nil); ok || rej == nil || rej.Code != seam.RejectShuttingDown {
			t.Fatalf("post-close admission under %q: %v %v", key, ok, rej)
		}
	}
}

// Routes without a key of their own: a command that names a conversation joins
// that conversation's queue, any other command its route's; controls and reads
// have none.
func TestDefaultLaneKey(t *testing.T) {
	withConv := Envelope{SchemaVersion: "s.v1", Payload: []byte(`{"conversation_id":"c1"}`)}
	bare := Envelope{SchemaVersion: "s.v1", Payload: []byte(`{}`)}
	if got := defaultLaneKey(seam.LaneCommand, withConv); got != ConversationKey("c1") {
		t.Fatalf("conversation command key = %q", got)
	}
	if got := defaultLaneKey(seam.LaneCommand, bare); got != routeKey("s.v1") {
		t.Fatalf("route key = %q", got)
	}
	for _, lane := range []seam.AdmissionLane{seam.LaneCancel, seam.LaneDiagnostic} {
		if got := defaultLaneKey(lane, withConv); got != "" {
			t.Fatalf("%s lane key = %q, want none", lane, got)
		}
	}
}
