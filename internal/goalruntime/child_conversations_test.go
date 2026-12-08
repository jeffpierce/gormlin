package goalruntime

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type childConversationRecoveryReader struct {
	mu    sync.Mutex
	calls int
	fail  error
}

func (r *childConversationRecoveryReader) ReadGoalChildAdmissions(context.Context, seam.OpaqueID) ([]seam.ChildAdmission, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	if r.fail != nil {
		return nil, r.fail
	}
	return nil, nil
}

func (*childConversationRecoveryReader) ReadGoalChildAttributionSource(context.Context, seam.OpaqueID, seam.OpaqueID) (seam.GoalChildWorkSource, error) {
	return seam.GoalChildWorkSource{}, nil
}

type capturedChildRecoveryRetry struct {
	delay time.Duration
	run   func()
}

type capturedChildRecoveryTimer struct{}

func (capturedChildRecoveryTimer) Stop() bool { return true }

func TestChildConversationRecoveryErrorHoldsAndRetriesInbox(t *testing.T) {
	r, _, _, _, _, _ := childWakeRetryFixture(t)
	reader := &childConversationRecoveryReader{fail: errors.New("admission read unavailable")}
	r.SetGoalChildAttributionSourceReader(reader)

	var retries []capturedChildRecoveryRetry
	oldSchedule := scheduleChildConversationRecovery
	scheduleChildConversationRecovery = func(delay time.Duration, run func()) childConversationRecoveryTimer {
		retries = append(retries, capturedChildRecoveryRetry{delay: delay, run: run})
		return capturedChildRecoveryTimer{}
	}
	defer func() { scheduleChildConversationRecovery = oldSchedule }()

	const conversation = seam.OpaqueID("child-chat")
	key := childConversationRecoveryKey{runtime: r, conversation: conversation}
	defer func() {
		childConversationRecoveries.Lock()
		delete(childConversationRecoveries.states, key)
		childConversationRecoveries.Unlock()
	}()
	released := make(chan seam.GoalChildRelease, 1)
	stop := r.OnGoalChildConversationsReleased(func(release seam.GoalChildRelease) { released <- release })
	defer stop()

	_, _, held, err := r.HoldGoalChildConversation(context.Background(), conversation)
	if !held || !errors.Is(err, reader.fail) {
		t.Fatalf("recovery failure must hold queued work: held=%v err=%v", held, err)
	}
	if len(retries) != 1 || retries[0].delay != time.Second {
		t.Fatalf("first bounded retry = %+v; want one retry after 1s", retries)
	}
	reader.mu.Lock()
	reader.fail = nil
	reader.mu.Unlock()
	retries[0].run()
	select {
	case release := <-released:
		if len(release.Conversations) != 1 || release.Conversations[0] != conversation {
			t.Fatalf("recovered inbox release = %+v", release)
		}
	default:
		t.Fatal("successful recovery did not reschedule the held inbox")
	}
	childConversationRecoveries.Lock()
	_, remainsHeld := childConversationRecoveries.states[key]
	childConversationRecoveries.Unlock()
	if remainsHeld {
		t.Fatal("successful recovery left the runtime error hold registered")
	}
}

func TestChildConversationRecoveryRetriesAreBounded(t *testing.T) {
	r, _, _, _, _, _ := childWakeRetryFixture(t)
	r.SetGoalChildAttributionSourceReader(&childConversationRecoveryReader{fail: errors.New("still unavailable")})

	var retries []capturedChildRecoveryRetry
	oldSchedule := scheduleChildConversationRecovery
	scheduleChildConversationRecovery = func(delay time.Duration, run func()) childConversationRecoveryTimer {
		retries = append(retries, capturedChildRecoveryRetry{delay: delay, run: run})
		return capturedChildRecoveryTimer{}
	}
	defer func() { scheduleChildConversationRecovery = oldSchedule }()

	const conversation = seam.OpaqueID("child-chat-bounded")
	key := childConversationRecoveryKey{runtime: r, conversation: conversation}
	defer func() {
		childConversationRecoveries.Lock()
		delete(childConversationRecoveries.states, key)
		childConversationRecoveries.Unlock()
	}()
	_, _, _, _ = r.HoldGoalChildConversation(context.Background(), conversation)
	for i := 0; i < maxChildConversationRecoveryRetries; i++ {
		retries[i].run()
	}
	want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second}
	if len(retries) != len(want) {
		t.Fatalf("scheduled %d retries, want bounded schedule %v", len(retries), want)
	}
	for i, delay := range want {
		if retries[i].delay != delay {
			t.Fatalf("retry %d delay = %s, want %s", i+1, retries[i].delay, delay)
		}
	}
	childConversationRecoveries.Lock()
	state := childConversationRecoveries.states[key]
	childConversationRecoveries.Unlock()
	if state == nil || !state.exhausted || state.timer != nil {
		t.Fatalf("retries did not stop at the bound: %+v", state)
	}
}
