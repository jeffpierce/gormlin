package bridge

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Through the real router: a send for conversation X that is slow delays a
// send for conversation Y and a message cancel not at all, while a second send
// for X waits behind the first and then runs.
func TestRouterSendsAreOrderedPerConversationAndNeverBlockAnotherOrACancel(t *testing.T) {
	ch := &fakePageChannel{}
	release := make(chan struct{})
	var mu sync.Mutex
	started := map[seam.OpaqueID][]string{}
	enteredX := make(chan struct{})
	auth := &fakeAuthority{
		sendFunc: func(_ context.Context, cmd seam.SendCommand, _ message.Sink) (seam.Accepted, error) {
			mu.Lock()
			started[cmd.ConversationID] = append(started[cmd.ConversationID], string(cmd.CommandID))
			first := cmd.ConversationID == "X" && len(started["X"]) == 1
			mu.Unlock()
			if first {
				close(enteredX)
				<-release
			}
			return seam.Accepted{}, nil
		},
		cancelFunc: func(context.Context, seam.OpaqueID) (seam.CancelOutcome, error) {
			return seam.CancelledBeforeStart, nil
		},
	}
	lanes := NewLanes(nil)
	Attach(ch, Deps{Authority: auth, Store: &fakeStore{}, Lanes: lanes})
	defer lanes.Close(context.Background())
	send := func(corr string, conv seam.OpaqueID) {
		ch.invoke("command", rawEnvelope(t, SchemaMessageSend, corr, map[string]any{"command_id": corr, "conversation_id": conv, "model_binding_id": "b"}))
	}
	send("x1", "X")
	waitFor(t, enteredX)
	send("x2", "X")
	send("y1", "Y")
	ch.invoke("command", rawEnvelope(t, SchemaMessageCancel, "cancel-1", map[string]any{"target_operation_id": "op"}))
	deadline := time.Now().Add(2 * time.Second)
	for {
		mu.Lock()
		gotY := len(started["Y"]) == 1
		mu.Unlock()
		if gotY && len(ch.snapshot()) >= 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("Y send or cancel waited behind a slow send for X (posts %d)", len(ch.snapshot()))
		}
		time.Sleep(2 * time.Millisecond)
	}
	mu.Lock()
	if n := len(started["X"]); n != 1 {
		mu.Unlock()
		t.Fatalf("second send for X started while the first still ran: %v", started["X"])
	}
	mu.Unlock()
	if depth := lanes.Depths()[seam.LaneCommand].Depth; depth != 1 {
		t.Fatalf("queued behind X = %d, want the one second send", depth)
	}
	close(release)
	deadline = time.Now().Add(2 * time.Second)
	for {
		mu.Lock()
		got := fmt.Sprint(started["X"])
		mu.Unlock()
		if got == "[x1 x2]" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("sends for X ran as %s, want [x1 x2]", got)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// The startup router has no lanes until Publish sets them while replies are
// already being posted; go test -race fails here if the field is read plainly.
func TestRouterLanesAreSafeToReadWhileTheyArePublished(t *testing.T) {
	r := &Router{ch: &fakePageChannel{}}
	lanes := NewLanes(nil)
	defer lanes.Close(context.Background())
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 500; i++ {
			r.setLanes(lanes)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 500; i++ {
			_ = r.postTo("reply", struct{}{}, "corr")
		}
	}()
	wg.Wait()
}
