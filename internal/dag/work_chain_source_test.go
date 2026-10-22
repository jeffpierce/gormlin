package dag

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestChildSourcesSuppressCompletedHandoffDespiteAnotherFailure(t *testing.T) {
	ctx := context.Background()
	f := newChainFixture(t)
	first := f.accept(t, f.child.Child, 1, "", "", false)
	r := f.handoff(t)
	next := f.accept(t, *r.Successor, 2, first.OperationID, r.CommandID, false)
	f.finish(t, next, seam.OutcomeFailed, "")
	page, err := f.s.ReadChildOutcomeSources(ctx, f.p, f.child.WorkOriginID, "", 25)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Sources) != 1 || page.Sources[0].Source.OperationID != next.OperationID {
		t.Fatalf("handoff leaked through unrelated noncompleted result: %+v", page.Sources)
	}
	obs := f.capture(t, next)
	if obs.Source.OperationID != next.OperationID || obs.Outcome != seam.OutcomeFailed || obs.Child != f.child.Child {
		t.Fatalf("successor source/admission coordinate lost: %+v", obs)
	}
	// The historical closeout is still explicitly readable, never rewritten.
	old := f.capture(t, first)
	if old.Source.OperationID != first.OperationID || old.Outcome != seam.OutcomeCompleted {
		t.Fatal("original history lost")
	}
}

func TestJobsStopTargetsLatestAndFencesContinuation(t *testing.T) {
	ctx := context.Background()
	for _, gap := range []bool{true, false} {
		f := newChainFixture(t)
		first := f.accept(t, f.child.Child, 1, "", "", false)
		r := f.handoff(t)
		target := first
		if !gap {
			target = f.accept(t, *r.Successor, 2, first.OperationID, r.CommandID, false)
		}
		stopped, err := f.s.StopChildWork(ctx, f.p, seam.ChildStopCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, ChildWorkOriginID: f.child.WorkOriginID})
		if err != nil || stopped.WorkStop == nil || stopped.Invocation == nil || stopped.Invocation.Accepted.OperationID != target.OperationID {
			t.Fatalf("latest stop=%+v err=%v", stopped, err)
		}
		if stopped.WorkStop.Child != f.child.Child || stopped.WorkStop.LatestOperationID != target.OperationID {
			t.Fatal("original admission/latest source conflated")
		}
		if gap {
			w, e := f.s.NewWorkDispatch(f.p, f.endpoint, seam.WorkDispatchCommand{CommandID: seam.NewOpaqueID(), WorkOriginID: f.child.WorkOriginID, ProducerRevision: 1, Target: *r.Successor, ExpectedConfigRevision: 1, Sequence: 2, PreviousOperationID: first.OperationID, RolloverCommandID: r.CommandID})
			if e != nil {
				t.Fatal(e)
			}
			if _, _, e = w.Prepare(ctx); e == nil {
				t.Fatal("stopped origin admitted successor")
			}
		} else {
			f.finish(t, target, seam.OutcomeCancelled, "")
			if f.capture(t, target).Outcome != seam.OutcomeCancelled {
				t.Fatal("actual latest cancellation lost")
			}
		}
		original, e := f.s.StopUnadmittedChild(ctx, f.p, seam.ChildStopCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, ChildWorkOriginID: f.child.WorkOriginID})
		if e != nil || original.Disposition != "already_admitted" || original.Invocation.Accepted.OperationID != first.OperationID {
			t.Fatalf("pre-admission invariant changed: %+v %v", original, e)
		}
	}
}

func TestQualifiedInvocationPreservesAcceptedRebase(t *testing.T) {
	ctx := context.Background()
	f := newChainFixture(t)
	// A normal retained turn advances the child before its saved work plan is
	// admitted. WorkDispatch explicitly permits this accepted-head rebase.
	a := seam.Accepted{Envelope: seam.Envelope{OperationID: seam.NewOpaqueID(), ConfigRevision: seam.ConfigRevisionInt(1)}, CommandID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(),
		ConversationID: f.child.Child.ConversationID, ConversationHeadID: f.child.Child.HeadID, ExpectedConversationGeneration: f.child.Child.Generation, StandingAgentID: f.child.Child.StandingAgentID, MessageID: seam.NewOpaqueID(), MessageGeneration: 1, Input: &seam.Content{}}
	f.finish(t, a, seam.OutcomeCompleted, "intervening retained turn")
	first := f.accept(t, f.child.Child, 1, "", "", true)
	if first.ExpectedConversationGeneration == f.child.Child.Generation {
		t.Fatal("fixture did not rebase")
	}
	r := f.handoff(t)
	next := f.accept(t, *r.Successor, 2, first.OperationID, r.CommandID, false)
	read, err := f.l.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	qualified, err := conversation.ReadQualifiedWorkInvocationTx(ctx, read, f.identity, f.child.WorkOriginID, next.OperationID)
	if err != nil || qualified.Invocation.Accepted.OperationID != next.OperationID {
		t.Fatalf("legitimate rebase rejected: %+v %v", qualified, err)
	}
	old, err := conversation.ReadQualifiedWorkInvocationTx(ctx, read, f.identity, f.child.WorkOriginID, first.OperationID)
	if err != nil || old.Invocation.Command.Target != f.child.Child || old.Invocation.Accepted.ExpectedConversationGeneration == old.Invocation.Command.Target.Generation {
		t.Fatalf("plan/accepted observations collapsed: %+v %v", old, err)
	}
}
