package message

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type ceremonyProviderLiveControl struct{ state seam.ProviderLiveState }

func (p ceremonyProviderLiveControl) Snapshot() seam.ProviderLiveState { return p.state }
func (p ceremonyProviderLiveControl) Apply(context.Context, seam.ProviderLiveCommand, func(context.Context) error) (seam.ProviderLiveResult, error) {
	return seam.ProviderLiveResult{}, nil
}

func TestStaleProviderLiveCallbacksAreDropped(t *testing.T) {
	t.Run("registration", func(t *testing.T) {
		op := &opState{operationID: "operation"}
		a := &Authority{log: slog.New(slog.NewTextHandler(io.Discard, nil)), inFlight: map[seam.OpaqueID]*opState{"operation": op}}
		replacement := &liveInvocation{op: op}
		a.live = &liveControlOwner{invocations: map[seam.OpaqueID]*liveInvocation{"operation": replacement}}
		stale := &liveInvocation{authority: a, op: op, target: seam.LiveControlTarget{OperationID: "operation"}}
		state := seam.ProviderLiveState{ParticipantID: "participant", Revision: 1, Phase: seam.ProviderLiveRunning}
		registration, err := stale.register(context.Background(), ceremonyProviderLiveControl{state: state})
		if err == nil || err.Error() != "live provider registration stale" || registration != nil {
			t.Fatalf("stale registration did not preserve its cause: registration=%v err=%v", registration, err)
		}
	})
	t.Run("publication", func(t *testing.T) {
		op := &opState{operationID: "operation"}
		a := &Authority{log: slog.New(slog.NewTextHandler(io.Discard, nil)), inFlight: map[seam.OpaqueID]*opState{"operation": op}}
		v := &liveInvocation{authority: a, op: op, handle: ceremonyProviderLiveControl{}, target: seam.LiveControlTarget{
			OperationID: "operation", Provider: seam.ProviderLiveState{ParticipantID: "participant", Revision: 2},
		}}
		a.live = &liveControlOwner{invocations: map[seam.OpaqueID]*liveInvocation{"operation": v}}
		older := seam.ProviderLiveState{ParticipantID: "participant", Revision: 1, Phase: seam.ProviderLiveRunning}
		if err := v.Publish(context.Background(), older); err != nil {
			t.Fatalf("older revision was not dropped: %v", err)
		}
		if v.target.Provider.Revision != 2 {
			t.Fatalf("older provider state replaced current revision: %+v", v.target.Provider)
		}
		changedParticipant := seam.ProviderLiveState{ParticipantID: "replacement", Revision: 3, Phase: seam.ProviderLiveRunning}
		if err := v.Publish(context.Background(), changedParticipant); err == nil || err.Error() != "live publication participant changed" {
			t.Fatalf("participant change was reported as successful: %v", err)
		}
		if v.target.Provider.ParticipantID != "participant" || v.target.Provider.Revision != 2 {
			t.Fatalf("participant change replaced the current provider owner: %+v", v.target.Provider)
		}
	})
}
