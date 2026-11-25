package message

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCurrentHeadAdmissionRetriesOnlyBeforeEffect(t *testing.T) {
	store := newFakeStore()
	conversationID := seam.OpaqueID("head-race-conversation")
	store.seed(seam.Conversation{ConversationID: conversationID, StandingAgentID: seam.StandingAgentID, HeadID: "head-one", Generation: 1})
	done := make(chan seam.OpaqueID, 1)
	adapter := &fakeAdapter{bindingID: testBindingID, behavior: func(_ context.Context, req seam.DispatchRequest, _ seam.StreamSink) (seam.DispatchOutcome, error) {
		if req.Command.ConversationHeadID != "head-two" || req.Command.ExpectedConversationGeneration != 2 || req.Binding != testBinding() {
			t.Errorf("wrong accepted dispatch: command=%+v binding=%+v", req.Command, req.Binding)
		}
		return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted}, nil
	}}
	a := newTestAuthority(t, store, adapter, &fakeResolver{ref: "head-race-credential"}, func(id seam.OpaqueID) { done <- id })
	cmd := newTestCommand(conversationID, "old-caller-head", 0)
	admissions := 0
	var operation seam.OpaqueID
	accepted, err := a.send(context.Background(), cmd, &fakeSink{}, func(_ context.Context, resolved seam.SendCommand, accepted seam.Accepted) (*seam.Accepted, error) {
		admissions++
		if adapter.callCount() != 0 {
			t.Fatal("provider ran during unresolved durable admission")
		}
		if admissions == 1 {
			operation = accepted.OperationID
			store.seed(seam.Conversation{ConversationID: conversationID, StandingAgentID: seam.StandingAgentID, HeadID: "head-two", Generation: 2})
			return nil, seam.TypedError{Code: seam.CodeGenerationStale, UnderlyingCause: seam.UnderlyingCause{Source: "conversation.journal", Type: "stale_admission_head"}}
		}
		if accepted.OperationID != operation || resolved.ConversationHeadID != "head-two" || accepted.ConversationHeadID != "head-two" || accepted.Causal.ConversationHeadID != "head-two" {
			t.Fatalf("head retry changed operation or retained old head: %+v", accepted)
		}
		return nil, nil
	}, nil)
	if err != nil || accepted.State != seam.AcceptanceAccepted {
		t.Fatalf("head race was not transparently resolved: accepted=%+v err=%v", accepted, err)
	}
	waitTerminal(t, done)
	if admissions != 2 || adapter.callCount() != 1 {
		t.Fatalf("admissions=%d dispatches=%d; want two pre-effect admissions, one dispatch", admissions, adapter.callCount())
	}
	t.Logf("operation=%s caller_head=%s accepted_head=%s admissions=%d adapter_calls=%d", operation, cmd.ConversationHeadID, accepted.ConversationHeadID, admissions, adapter.callCount())
}

func TestCurrentHeadAdmissionPreservesStandingOwner(t *testing.T) {
	store := newFakeStore()
	store.seed(seam.Conversation{ConversationID: "other-owner-conversation", StandingAgentID: "other-owner", HeadID: "current-head", Generation: 7})
	adapter := &fakeAdapter{bindingID: testBindingID}
	a := newTestAuthority(t, store, adapter, &fakeResolver{ref: "owner-credential"}, nil)
	accepted, err := a.Send(context.Background(), newTestCommand("other-owner-conversation", "stale-head", 1), &fakeSink{})
	if err != nil || accepted.State != seam.AcceptanceRejected || accepted.Error == nil || accepted.Error.UnderlyingCause.Type != "conversation_owner_mismatch" || adapter.callCount() != 0 {
		t.Fatalf("wrong owner was not refused before effect: accepted=%+v err=%v calls=%d", accepted, err, adapter.callCount())
	}
}

func TestCurrentHeadAdmissionStopsOnCancellationOrOtherFailure(t *testing.T) {
	for _, scenario := range []string{"cancelled", "other-cause"} {
		t.Run(scenario, func(t *testing.T) {
			store := newFakeStore()
			store.seed(seam.Conversation{ConversationID: "pre-effect-failure", StandingAgentID: seam.StandingAgentID, HeadID: "current-head", Generation: 1})
			adapter := &fakeAdapter{bindingID: testBindingID}
			a := newTestAuthority(t, store, adapter, &fakeResolver{ref: "failure-credential"}, nil)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls := 0
			accepted, err := a.send(ctx, newTestCommand("pre-effect-failure", "old-head", 0), &fakeSink{}, func(context.Context, seam.SendCommand, seam.Accepted) (*seam.Accepted, error) {
				calls++
				cause := "unrelated_failure"
				if scenario == "cancelled" {
					cancel()
					cause = "stale_admission_head"
				}
				return nil, seam.TypedError{Code: seam.CodeGenerationStale, UnderlyingCause: seam.UnderlyingCause{Source: "conversation.journal", Type: cause}}
			}, nil)
			if err != nil || accepted.State != seam.AcceptanceRejected || calls != 1 || adapter.callCount() != 0 {
				t.Fatalf("pre-effect failure repeated or dispatched: accepted=%+v err=%v admissions=%d dispatches=%d", accepted, err, calls, adapter.callCount())
			}
		})
	}
}

// A message whose chat moved after acceptance is sent on the current head
// (gormlin:199); only a policy restore keeps the exact accepted history.
func TestAcceptedHistoryHeadMovement(t *testing.T) {
	store := newFakeStore()
	store.seed(seam.Conversation{ConversationID: "accepted-history", StandingAgentID: seam.StandingAgentID, HeadID: "later-head", Generation: 2})
	a := newTestAuthority(t, store, &fakeAdapter{bindingID: testBindingID}, &fakeResolver{ref: "history-credential"}, nil)
	cmd := newTestCommand("accepted-history", "accepted-head", 1)
	if _, failure := a.loadDispatchHistory(context.Background(), &cmd, true, a.log); failure != nil {
		t.Fatalf("dispatch refused a moved head instead of sending on it: %+v", failure)
	}
	if cmd.ConversationHeadID != "later-head" || cmd.ExpectedConversationGeneration != 2 || cmd.Causal.ConversationHeadID != "later-head" {
		t.Fatalf("command not moved to the current head: head=%s generation=%d causal=%s", cmd.ConversationHeadID, cmd.ExpectedConversationGeneration, cmd.Causal.ConversationHeadID)
	}
	restore := newTestCommand("accepted-history", "accepted-head", 1)
	_, failure := a.loadDispatchHistory(context.Background(), &restore, false, a.log)
	if failure == nil || failure.Code != seam.CodeGenerationStale || restore.ConversationHeadID != "accepted-head" {
		t.Fatalf("policy restore did not keep the exact accepted history: %+v head=%s", failure, restore.ConversationHeadID)
	}
}
