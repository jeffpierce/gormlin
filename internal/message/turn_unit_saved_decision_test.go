package message

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// savingPermit's Prepare finishes saving a decision an earlier call left
// pending, as the conversation store's reconcile does, and replays it.
type savingPermit struct {
	entryPermit
	decision seam.WorkAdmissionDecision
}

func (p savingPermit) Prepare(ctx context.Context) (seam.SendCommand, *seam.Accepted, error) {
	seam.NoteWorkDecisionSaved(ctx, p.decision)
	observation := p.decision.Observation
	return seam.SendCommand{}, &observation, nil
}

// A replay whose Prepare saved the pending decision reports that commit; a
// plain replay of a decision already saved stays a noop with no effect.
func TestReplayThatSavedAPendingDecisionReportsTheCommit(t *testing.T) {
	w := watchTurns(t)
	a, cmd := turnRig(t, w, completes)
	observation := seam.Accepted{Envelope: seam.Envelope{OperationID: "op-pending"}, State: seam.AcceptanceRejected,
		ConversationID: cmd.ConversationID, CommandID: cmd.CommandID}
	decision := seam.WorkAdmissionDecision{DecisionID: "decision-1", ReceiptID: "receipt-1", Observation: observation, Outcome: seam.OutcomeFailed}
	if _, err := a.SendWork(context.Background(), savingPermit{entryPermit: entryPermit{matches: true}, decision: decision}, nil); err != nil {
		t.Fatal(err)
	}
	ev := w.next(t)
	if ev.Outcome != seam.UnitOutcomeCompleted || ev.Effect != seam.EffectCommitted || ev.MustRecord ||
		field(ev, "decision").String() != "replay_saved_pending_decision" ||
		field(ev, "work_decision_id").String() != "decision-1" || field(ev, "work_decision_receipt_id").String() != "receipt-1" {
		t.Fatalf("saved replay outcome %s effect %s fields %+v", ev.Outcome, ev.Effect, ev.Fields)
	}

	// The same replay with nothing saved by this call.
	if _, err := a.SendWork(context.Background(), entryPermit{matches: true, replay: &observation}, nil); err != nil {
		t.Fatal(err)
	}
	ev = w.next(t)
	if ev.Outcome != seam.UnitOutcomeNoop || ev.Effect != seam.EffectNone || field(ev, "decision").String() != "replay" {
		t.Fatalf("plain replay outcome %s effect %s decision %q", ev.Outcome, ev.Effect, field(ev, "decision"))
	}
	w.none(t)
}
