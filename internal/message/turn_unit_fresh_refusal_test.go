package message

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// failingAcceptSink refuses the accepted event, as a closed stream would.
type failingAcceptSink struct{ fakeSink }

func (*failingAcceptSink) Accepted(seam.Accepted) error { return errors.New("sink closed") }

// A fresh work refusal is saved as the work's decision before its events go
// out, so its turn reports a committed effect through send's cleanup, with
// the decision ids, even when the emit that follows fails. A refusal that
// replays another operation's decision saved nothing and stays at none.
func TestFreshWorkRefusalReportsTheDecisionItSaved(t *testing.T) {
	for _, tc := range []struct {
		name       string
		sink       Sink
		replayOf   seam.OpaqueID
		wantOut    seam.UnitOutcome
		wantEffect seam.EffectState
		wantErr    bool
	}{
		{name: "fresh", sink: &fakeSink{}, wantOut: seam.UnitOutcomeRefused, wantEffect: seam.EffectCommitted},
		{name: "fresh, emit fails", sink: &failingAcceptSink{}, wantOut: seam.UnitOutcomeRefused, wantEffect: seam.EffectCommitted, wantErr: true},
		{name: "other operation's decision", sink: &fakeSink{}, replayOf: "op-earlier", wantOut: seam.UnitOutcomeNoop, wantEffect: seam.EffectNone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := watchTurns(t)
			a, cmd := turnRig(t, w, completes)
			_, turn := a.startTurn(context.Background(), "op-refused", cmd)
			ctx := diag.ContextWithUnit(context.Background(), turn)
			typed := policyUnavailable("config_revision", "Could not read the revision", errors.New("store offline"))
			rejected := rejectedAccepted(seam.Envelope{OperationID: "op-refused"}, cmd, typed)
			observation := rejected
			if tc.replayOf != "" {
				observation.Envelope.OperationID = tc.replayOf
			}
			decide := func(context.Context, seam.SendCommand, seam.Accepted, seam.Outcome) (*seam.WorkAdmissionDecision, *seam.Accepted, error) {
				return &seam.WorkAdmissionDecision{DecisionID: "decision-3", ReceiptID: "receipt-3", Observation: observation, Outcome: seam.OutcomeFailed}, nil, nil
			}
			_, err := a.recordWorkRefusal(ctx, cmd, rejected, typed, tc.sink, decide, nil)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, want error %v", err, tc.wantErr)
			}
			settleUnqueuedTurn(turn, err) // what send's deferred cleanup runs
			turn.End(&err)
			ev := w.next(t)
			if ev.Outcome != tc.wantOut || ev.Effect != tc.wantEffect {
				t.Fatalf("outcome %s effect %s; want %s %s", ev.Outcome, ev.Effect, tc.wantOut, tc.wantEffect)
			}
			if tc.replayOf == "" && (field(ev, "work_decision_id").String() != "decision-3" || field(ev, "work_decision_receipt_id").String() != "receipt-3") {
				t.Fatalf("decision ids missing: %+v", ev.Fields)
			}
		})
	}
}
