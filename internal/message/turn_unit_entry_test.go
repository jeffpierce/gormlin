package message

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// entryPermit is a work admission whose Prepare answers with a fixed replay
// or error, so SendWork stops before send opens a turn.
type entryPermit struct {
	matches bool
	command seam.SendCommand
	replay  *seam.Accepted
	err     error
}

func (p entryPermit) MatchesStores(seam.MessageStore, seam.DispatchJournal) bool { return p.matches }
func (p entryPermit) Prepare(context.Context) (seam.SendCommand, *seam.Accepted, error) {
	return p.command, p.replay, p.err
}
func (entryPermit) BeginWorkDispatch(context.Context, seam.SendCommand, seam.Accepted) (*seam.Accepted, error) {
	return nil, errors.New("entry tests never begin dispatch")
}
func (entryPermit) RecordWorkDecision(context.Context, seam.SendCommand, seam.Accepted, seam.Outcome) (*seam.WorkAdmissionDecision, *seam.Accepted, error) {
	return nil, nil, errors.New("entry tests never record a decision")
}

// Each SendWork exit before send still writes one turn event: a replay of a
// settled operation is a noop with no effect here, a typed refusal is a
// routine refusal at its stage, and an untyped failure keeps its cause.
func TestSendWorkExitsBeforeSendWriteTheirTurn(t *testing.T) {
	w := watchTurns(t)
	a, cmd := turnRig(t, w, completes)
	ctx := context.Background()

	replay := &seam.Accepted{Envelope: seam.Envelope{OperationID: "op-settled"}, State: seam.AcceptanceAccepted}
	if res, err := a.SendWork(ctx, entryPermit{matches: true, command: cmd, replay: replay}, nil); err != nil || res.Accepted.OperationID != "op-settled" {
		t.Fatalf("replay = %+v, %v", res, err)
	}
	ev := w.next(t)
	if ev.Outcome != seam.UnitOutcomeNoop || ev.Effect != seam.EffectNone || ev.OperationID != "op-settled" ||
		field(ev, "decision").String() != "replay" || field(ev, "entry_stage").String() != "work_prepare" {
		t.Fatalf("replay event %+v", ev)
	}

	if _, err := a.SendWork(ctx, entryPermit{matches: false}, nil); err == nil {
		t.Fatal("a foreign capability was accepted")
	}
	ev = w.next(t)
	if ev.Outcome != seam.UnitOutcomeRefused || ev.Effect != seam.EffectNone || ev.MustRecord ||
		field(ev, "refusal_stage").String() != "work_capability" || ev.Cause.Type != "work_capability_invalid" {
		t.Fatalf("capability refusal event outcome %s effect %s stage %q cause %+v", ev.Outcome, ev.Effect, field(ev, "refusal_stage"), ev.Cause)
	}

	if _, err := a.SendWork(ctx, entryPermit{matches: true, command: cmd}, nil); err == nil {
		t.Fatal("a work command with no sink was accepted")
	}
	ev = w.next(t)
	if ev.Outcome != seam.UnitOutcomeRefused || field(ev, "refusal_stage").String() == "" {
		t.Fatalf("late refusal event outcome %s stage %q", ev.Outcome, field(ev, "refusal_stage"))
	}

	if _, err := a.SendWork(ctx, entryPermit{matches: true, err: errors.New("prepare read failed")}, nil); err == nil {
		t.Fatal("a failed Prepare was accepted")
	}
	ev = w.next(t)
	if ev.Outcome != seam.UnitOutcomeFailed || field(ev, "refusal_stage").String() != "work_prepare" || ev.Cause.Detail == "" {
		t.Fatalf("prepare failure event outcome %s stage %q cause %+v", ev.Outcome, field(ev, "refusal_stage"), ev.Cause)
	}
	w.none(t)
}
