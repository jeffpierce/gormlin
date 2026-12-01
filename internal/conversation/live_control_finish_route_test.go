package conversation

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestFinishRecordsObservedControlDespiteInconsistentSelfEvidence(t *testing.T) {
	previous := processFlight
	processFlight = &flightMemory{live: map[seam.OpaqueID]*liveRecord{}}
	t.Cleanup(func() { processFlight = previous })
	s := &Store{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	actor := seam.LiveControlActor{PrincipalID: "principal", Endpoint: &seam.SurfaceEndpoint{PrincipalID: "principal"}}
	command := seam.LiveControlCommand{CommandID: "finish-route", Action: seam.LiveControlStop, Actor: actor,
		Target: seam.LiveControlTarget{OperationID: "operation"}, State: seam.LiveControlEffectReserved}
	if err := s.Record(context.Background(), command); err != nil {
		t.Fatal(err)
	}
	result := seam.LiveControlResult{State: seam.LiveControlIssued, NoEffect: true, FinishedAt: time.Now().UTC()}
	if err := s.Finish(context.Background(), actor, command.CommandID, result); err != nil {
		t.Fatalf("finish refused an already observed control: %v", err)
	}
	saved, err := s.Load(context.Background(), actor, command.CommandID)
	if err != nil || saved.Result == nil || saved.State != seam.LiveControlIssued {
		t.Fatalf("finished control was not retained: %+v %v", saved, err)
	}
}
