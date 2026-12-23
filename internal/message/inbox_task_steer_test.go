package message

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// taskForcefulStore is a store whose steered operation is a Jobs worker's turn.
type taskForcefulStore struct {
	*forcefulStore
	withdrawErr error
	asked       bool
}

func (s *taskForcefulStore) SubmitInboxControl(ctx context.Context, req seam.LiveControlBegin) (seam.InboxControlSubmission, error) {
	s.asked = true
	return s.forcefulStore.SubmitInboxControl(ctx, req)
}

func (s *taskForcefulStore) TaskSteerTarget(_ context.Context, req seam.LiveControlBegin) (seam.OpaqueID, bool, error) {
	return req.Target.OperationID, true, nil
}

func (s *taskForcefulStore) WithdrawTaskHold(context.Context, seam.LiveControlCommand) (*seam.WithdrawnHold, error) {
	return nil, s.withdrawErr
}

func (s *taskForcefulStore) NoteSteerInterrupt(context.Context, seam.OpaqueID, string, *seam.WithdrawnHold) (seam.LiveControlCommand, error) {
	return seam.LiveControlCommand{}, nil
}

// A Jobs worker's turn is interrupted only once the steer's text is queued, so
// a text that cannot be queued, or that no turn will read, interrupts nothing.
func TestForcefulTaskSteerQueuesBeforeItInterrupts(t *testing.T) {
	for name, c := range map[string]struct {
		queue, withdraw error
		interrupted     bool
	}{
		"queued":         {interrupted: true},
		"not queued":     {queue: errors.New("the queue cannot be written")},
		"task ended now": {withdraw: errors.New("the attempt is over")},
	} {
		t.Run(name, func(t *testing.T) {
			a, plain, op := forcefulFixture(true)
			plain.submitErr = c.queue
			store := &taskForcefulStore{forcefulStore: plain, withdrawErr: c.withdraw}
			_, err := a.interruptTaskTurn(context.Background(), store, store, forcefulRequest(), time.Now())
			if plain.cancelledFirst {
				t.Fatal("the turn was interrupted before the text was queued")
			}
			if op.cancelRequested != c.interrupted || (err == nil) != c.interrupted {
				t.Fatalf("interrupted %v, err %v", op.cancelRequested, err)
			}
		})
	}
}

// orderedStore records what a turn's end wrote, in order.
type orderedStore struct {
	*fakeStore
	seam.InboxStore
	wrote []string
}

func (s *orderedStore) FinishInbox(_ context.Context, ids []seam.OpaqueID, _ seam.OpaqueID, state seam.InboxState, cause string) error {
	s.wrote = append(s.wrote, string(ids[0])+" "+string(state)+" "+cause)
	return nil
}

func (s *orderedStore) RecordReceipt(ctx context.Context, receipt seam.Receipt) error {
	s.wrote = append(s.wrote, "result")
	return s.fakeStore.RecordReceipt(ctx, receipt)
}

func (s *orderedStore) CommitPartial(ctx context.Context, result seam.Result, receipt seam.Receipt, input seam.Content) (seam.Commit, error) {
	kept := "history"
	if links := result.WorkingTurns.Turns[0].ControlLinks; links[0].InboxDeliveryState == seam.InboxStateDelivered {
		kept += " with the text"
	}
	s.wrote = append(s.wrote, kept)
	return s.fakeStore.CommitPartial(ctx, result, receipt, input)
}

// The task's next turn can start as soon as the cut turn's result is saved, so
// what that turn has to carry is back in the queue before.
func TestACutTurnsInputIsBackBeforeItsResultIsSaved(t *testing.T) {
	for name, c := range map[string]struct {
		left bool
		by   CancellationCause
		want string
	}{
		"not sent":        {by: cancellationCauseSteer, want: "typed pending interrupted_by_steer, result"},
		"sent":            {left: true, by: cancellationCauseSteer, want: "history with the text, typed delivered kept_in_history"},
		"stopped, unsent": {by: CancellationCauseOperatorStop, want: "result, typed failed ERR-CANCELLED, taken failed ERR-CANCELLED"},
	} {
		t.Run(name, func(t *testing.T) {
			conversation, head := seam.NewOpaqueID(), seam.NewOpaqueID()
			store := &orderedStore{fakeStore: newFakeStore()}
			store.seed(seam.Conversation{ConversationID: conversation, HeadID: head, Generation: 1, StandingAgentID: seam.StandingAgentID})
			a := newTestAuthority(t, store.fakeStore, &fakeAdapter{bindingID: testBindingID}, &fakeResolver{}, func(seam.OpaqueID) {})
			a.store = store
			job := &dispatchJob{cmd: newTestCommand(conversation, head, 1), sink: &fakeSink{}, receiptID: seam.NewOpaqueID(), possibleProviderEffect: c.left,
				op:                 &opState{operationID: seam.NewOpaqueID(), conversationID: conversation, cancelRequested: true, dispatchStarted: true, cancellationCause: c.by, inboxStartItems: []seam.OpaqueID{"typed"}},
				inboxBoundaryItems: []seam.OpaqueID{"taken"}, working: &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{{Role: seam.WorkingTurnUser, ControlLinks: []seam.WorkingTurnControlLink{{InboxItemID: "taken"}}}}}}
			a.recordNonCompleted(job, nil, nil, seam.DispatchOutcome{}, seam.TypedError{Code: seam.CodeCancelled, UnderlyingCause: c.by.underlying()}, seam.Timing{}, nil, "", a.log)
			if got := strings.Join(store.wrote, ", "); got != c.want {
				t.Fatalf("wrote %q, want %q", got, c.want)
			}
		})
	}
}

// A steer only ends the turn; a stop, before or after it, ends the work.
func TestAStopTakesThePlaceOfASteer(t *testing.T) {
	kind := func(op *opState) string { return op.cancellationCause.underlying().Type }
	stop := seam.WithCancelActor(context.Background(), seam.CancelActorOperator, "test")
	a, _, op := forcefulFixture(true)
	if _, err := a.CancelWithCause(context.Background(), op.operationID, cancellationCauseSteer); err != nil || kind(op) != seam.CauseInterruptedBySteer {
		t.Fatalf("after the steer: %q %v", kind(op), err)
	}
	if _, err := a.Cancel(stop, op.operationID); err != nil || op.cancellationCause != CancellationCauseOperatorStop {
		t.Fatalf("after the stop: %q %v", op.cancellationCause, err)
	}
	steered := cancellationCauseSteer.underlying()
	if got := a.stopAfterSteer(op, &steered); got.Type != "operation_cancelled" {
		t.Fatalf("the turn's recorded cause = %+v", got)
	}

	a, plain, op := forcefulFixture(true)
	if _, err := a.Cancel(stop, op.operationID); err != nil {
		t.Fatal(err)
	}
	store := &taskForcefulStore{forcefulStore: plain}
	if _, err := a.interruptTaskTurn(context.Background(), store, store, forcefulRequest(), time.Now()); err == nil || store.asked || op.cancellationCause != CancellationCauseOperatorStop {
		t.Fatalf("a steer after the stop: err %v, queued %v, cause %q", err, store.asked, op.cancellationCause)
	}
}
