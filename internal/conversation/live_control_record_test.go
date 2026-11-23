package conversation

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A control is recorded after its effect, can be read back and listed, and a
// repeated record of the same command identity leaves the first one standing.
func TestRecordKeepsFinishedControlAndIgnoresRepeat(t *testing.T) {
	previous := processFlight
	processFlight = &flightMemory{live: map[seam.OpaqueID]*liveRecord{}}
	t.Cleanup(func() { processFlight = previous })
	s := &Store{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	actor := seam.LiveControlActor{PrincipalID: "principal", Endpoint: &seam.SurfaceEndpoint{PrincipalID: "principal"}}
	command := seam.LiveControlCommand{CommandID: "stop-1", Action: seam.LiveControlStop, Actor: actor, State: seam.LiveControlIssued,
		Target: seam.LiveControlTarget{OperationID: "op"}, Result: &seam.LiveControlResult{State: seam.LiveControlIssued, Disposition: seam.LiveDispositionActed}}
	if err := s.Record(context.Background(), command); err != nil {
		t.Fatal(err)
	}
	repeat := command
	repeat.State, repeat.Result = seam.LiveControlAlreadyDone, &seam.LiveControlResult{State: seam.LiveControlAlreadyDone, Disposition: seam.LiveDispositionAlreadyStopping}
	if err := s.Record(context.Background(), repeat); err != nil {
		t.Fatalf("a repeated record must not be an error: %v", err)
	}
	loaded, err := s.Load(context.Background(), actor, "stop-1")
	if err != nil || loaded.Result == nil || loaded.Result.Disposition != seam.LiveDispositionActed {
		t.Fatalf("the first record must stand: %+v %v", loaded.Result, err)
	}
	history, err := s.History(context.Background(), actor, seam.LiveControlHistoryQuery{OperationID: "op", Limit: 10})
	if err != nil || len(history) != 1 || history[0].Result.Disposition != seam.LiveDispositionActed {
		t.Fatalf("history = %+v %v", history, err)
	}
}

// Who may control is the one refusal: a missing operation id is refused, an
// ordinary GUI actor passes whether or not the operation is on record.
func TestAuthorizeControlChecksActorNotOperationState(t *testing.T) {
	s := &Store{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	actor := seam.LiveControlActor{PrincipalID: "principal", Endpoint: &seam.SurfaceEndpoint{PrincipalID: "principal"}}
	known, err := s.AuthorizeControl(context.Background(), actor, "not-on-record")
	if err != nil || known {
		t.Fatalf("an unknown operation is a not-found answer, not a refusal: known=%v err=%v", known, err)
	}
	if _, err = s.AuthorizeControl(context.Background(), actor, ""); err == nil {
		t.Fatal("a missing operation id must be refused")
	}
	if _, err = s.AuthorizeControl(context.Background(), seam.LiveControlActor{PrincipalID: "x"}, "op"); err == nil {
		t.Fatal("an AI actor without its own tool call must be refused")
	}
}
