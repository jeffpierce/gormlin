package message

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// steerHoldStore has one child result queued in a child conversation and
// records which items a steer prepared and settled.
type steerHoldStore struct {
	seam.MessageStore
	mu       sync.Mutex
	pending  []seam.InboxItem
	prepared []seam.OpaqueID
	finished []seam.InboxState
}

func (s *steerHoldStore) ListPendingInboxForConversation(context.Context, seam.OpaqueID, seam.OpaqueID) ([]seam.InboxItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]seam.InboxItem(nil), s.pending...), nil
}

func (s *steerHoldStore) PrepareInboxSteer(_ context.Context, _, _, item seam.OpaqueID) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prepared = append(s.prepared, item)
	return true, nil
}

func (s *steerHoldStore) FinishInbox(_ context.Context, _ []seam.OpaqueID, _ seam.OpaqueID, state seam.InboxState, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.finished = append(s.finished, state)
	return nil
}

// fixedGoalHold answers every hold check with the same goal state.
type fixedGoalHold struct {
	state seam.GoalState
	err   error
	asked []seam.OpaqueID
}

func (h *fixedGoalHold) HoldGoalChildConversation(_ context.Context, conversation seam.OpaqueID) (seam.OpaqueID, seam.GoalState, bool, error) {
	h.asked = append(h.asked, conversation)
	return "goal", h.state, seam.GoalChildWorkHeld(h.state), h.err
}

func (h *fixedGoalHold) OnGoalChildConversationsReleased(func(seam.GoalChildRelease)) func() {
	return func() {}
}

// A native turn running in a child conversation is offered that
// conversation's child results through the steer only while the goal that
// started it can run. While the goal is paused the results stay queued,
// unclaimed, and nothing reaches the provider.
func TestSteerLeavesHeldChildResultsQueued(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state seam.GoalState
		err   error
		takes bool
	}{
		{"active", seam.GoalActive, nil, true},
		{"paused", seam.GoalPaused, nil, false},
		{"exhausted", seam.GoalBudgetExhausted, nil, false},
		{"stopped", seam.GoalStopped, nil, false},
		{"unknown", "", errors.New("goal read failed"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := &steerNowProvider{canSteer: true, result: seam.ProviderLiveResult{Issued: true, Acknowledged: true}}
			a, _ := steerNowFixture(provider)
			a.inFlight["op"].conversationID = "child-conversation"
			result := seam.InboxItem{ItemID: "result-1", ConversationID: "child-conversation", Origin: seam.InboxOriginWake,
				State: seam.InboxStatePending, Content: seam.TextContent("the child finished"),
				ChildResult: &seam.InboxChildResult{}}
			store := &steerHoldStore{pending: []seam.InboxItem{result}}
			a.store = store
			hold := &fixedGoalHold{state: tc.state, err: tc.err}
			a.goalChildHolds = hold
			a.steerPendingChildResults("child-conversation", "op", &childSteerState{operation: "op", tried: map[seam.OpaqueID]bool{}})
			if len(hold.asked) == 0 {
				t.Fatal("the steer never asked the goal whether it holds the conversation")
			}
			if tc.takes {
				if len(store.prepared) != 1 || len(provider.texts) != 1 {
					t.Fatalf("running goal: prepared %v, sent %v; want the result steered", store.prepared, provider.texts)
				}
				return
			}
			if len(store.prepared) != 0 || len(store.finished) != 0 || len(provider.texts) != 0 {
				t.Fatalf("%s goal: prepared %v, settled %v, sent %v; want the result left queued", tc.state, store.prepared, store.finished, provider.texts)
			}
		})
	}
}

// The runtime is retained across message authority replacement. The old
// authority must stop receiving child inbox releases as soon as it closes.
type trackedGoalHold struct {
	fixedGoalHold
	listeners int
}

func (h *trackedGoalHold) OnGoalChildConversationsReleased(func(seam.GoalChildRelease)) func() {
	h.listeners++
	return func() { h.listeners-- }
}

type holdRegistrationExecution struct {
	seam.GoalExecutionSnapshotAuthority
	*trackedGoalHold
}

func TestGoalChildReleaseSubscriptionIsRemovedOnClose(t *testing.T) {
	holds := &trackedGoalHold{}
	cfg := Config{GoalExecutions: holdRegistrationExecution{trackedGoalHold: holds}}
	first := New(cfg)
	first.Close()
	first.Close()
	if holds.listeners != 0 {
		t.Fatalf("closed authority left %d listeners", holds.listeners)
	}
	second := New(cfg)
	defer second.Close()
	if holds.listeners != 1 {
		t.Fatalf("replacement authority has %d listeners, want one", holds.listeners)
	}
}
