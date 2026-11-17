package message

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type steerNowStore struct{ seam.LiveControlStore }

func (steerNowStore) Qualify(_ context.Context, _ seam.LiveControlActor, target seam.LiveControlTarget) (seam.LiveControlTarget, error) {
	return target, nil
}

func (steerNowStore) Load(context.Context, seam.LiveControlActor, seam.OpaqueID) (seam.LiveControlCommand, error) {
	return seam.LiveControlCommand{}, errors.New("no stored command")
}

// steerNowProvider is a local stand-in for a provider that can take input
// into its running turn. It opens no process or connection.
type steerNowProvider struct {
	canSteer bool
	result   seam.ProviderLiveResult
	texts    []string
}

func (p *steerNowProvider) Snapshot() seam.ProviderLiveState {
	return seam.ProviderLiveState{ParticipantID: "participant", Revision: 1, Phase: seam.ProviderLiveRunning, CanSteer: p.canSteer,
		Session: seam.ProviderSession{ProviderSessionID: "thread", ProviderTurnID: "turn"}}
}

func (p *steerNowProvider) Apply(ctx context.Context, command seam.ProviderLiveCommand, before func(context.Context) error) (seam.ProviderLiveResult, error) {
	if command.Action != seam.ProviderLiveSteer {
		return seam.ProviderLiveResult{}, nil
	}
	if err := before(ctx); err != nil {
		return seam.ProviderLiveResult{}, err
	}
	p.texts = append(p.texts, command.Text)
	return p.result, nil
}

func steerNowFixture(provider *steerNowProvider) (*Authority, seam.LiveControlBegin) {
	a := &Authority{log: slog.New(slog.NewTextHandler(io.Discard, nil)), inFlight: map[seam.OpaqueID]*opState{}}
	op := &opState{operationID: "op"}
	target := seam.LiveControlTarget{OperationID: "op", Provider: seam.ProviderLiveState{ParticipantID: "participant"}}
	v := &liveInvocation{authority: a, op: op, target: target, handle: provider}
	a.inFlight["op"] = op
	a.live = &liveControlOwner{store: steerNowStore{}, invocations: map[seam.OpaqueID]*liveInvocation{"op": v}}
	return a, seam.LiveControlBegin{CommandID: "steer-1", Action: seam.LiveControlSteer, Text: "use the other branch", Target: target}
}

// A steer to a worker waiting on a hold is that hold's answer; nothing is
// sent to the provider and nothing is queued.
func TestSteerAnswersTheHoldTheWorkerWaitsOn(t *testing.T) {
	provider := &steerNowProvider{canSteer: true, result: seam.ProviderLiveResult{Issued: true, Acknowledged: true}}
	a, req := steerNowFixture(provider)
	var answered []string
	a.SetHoldAnswerer(func(_ context.Context, operation seam.OpaqueID, text string) (bool, error) {
		answered = append(answered, string(operation)+":"+text)
		return true, nil
	})
	command, delivered := a.steerNow(context.Background(), req)
	if !delivered || command.State != seam.LiveControlAcknowledged || command.Result == nil || command.Result.Reason != "hold_answered" {
		t.Fatalf("hold answer: delivered=%v command=%+v", delivered, command)
	}
	if len(answered) != 1 || answered[0] != "op:use the other branch" || len(provider.texts) != 0 {
		t.Fatalf("answered=%v provider=%v", answered, provider.texts)
	}
	if again, ok := a.steerNow(context.Background(), req); !ok || again.ReceiptID != command.ReceiptID || len(answered) != 1 {
		t.Fatal("the same steer command was delivered a second time")
	}
	if read, err := a.ReadLiveControl(context.Background(), req.Actor, req.CommandID); err != nil || read.ReceiptID != command.ReceiptID {
		t.Fatalf("delivered steer not readable by its command id: err=%v command=%+v", err, read)
	}
}

// With no hold, a steer goes into the provider's running turn at once.
func TestSteerGoesIntoTheRunningTurn(t *testing.T) {
	provider := &steerNowProvider{canSteer: true, result: seam.ProviderLiveResult{Issued: true, Acknowledged: true, ReturnedTurnID: "turn", Reason: "steer_acknowledged"}}
	a, req := steerNowFixture(provider)
	a.SetHoldAnswerer(func(context.Context, seam.OpaqueID, string) (bool, error) { return false, nil })
	command, delivered := a.steerNow(context.Background(), req)
	if !delivered || command.State != seam.LiveControlAcknowledged || len(provider.texts) != 1 || provider.texts[0] != req.Text {
		t.Fatalf("native steer: delivered=%v state=%q sent=%v", delivered, command.State, provider.texts)
	}
}

// The queue is the fallback only: when the provider cannot take input into
// its turn, or definitely refuses it, the caller queues the text.
func TestSteerFallsBackToTheQueueOnlyWhenRefused(t *testing.T) {
	for name, provider := range map[string]*steerNowProvider{
		"cannot steer": {canSteer: false},
		"rejected":     {canSteer: true, result: seam.ProviderLiveResult{Issued: true, Reason: "steer_rejected"}},
		"not issued":   {canSteer: true, result: seam.ProviderLiveResult{Reason: "control_target_stale_or_unavailable"}},
	} {
		a, req := steerNowFixture(provider)
		if _, delivered := a.steerNow(context.Background(), req); delivered {
			t.Fatalf("%s: reported delivered", name)
		}
	}
	unconfirmed := &steerNowProvider{canSteer: true, result: seam.ProviderLiveResult{Issued: true, Reason: "steer_effect_unobserved"}}
	a, req := steerNowFixture(unconfirmed)
	if command, delivered := a.steerNow(context.Background(), req); !delivered || command.State != seam.LiveControlIssued {
		t.Fatalf("a steer that may have landed would be queued again: delivered=%v state=%q", delivered, command.State)
	}
}
