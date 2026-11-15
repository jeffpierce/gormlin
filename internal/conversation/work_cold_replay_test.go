package conversation

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestColdWorkReplayUsesOriginalAcceptanceAndHoldsUnknown(t *testing.T) {
	s, producer, dispatch, send, accepted := workStopFixture(t)
	if _, err := dispatch.BeginWorkDispatch(context.Background(), send, accepted); err != nil {
		t.Fatal(err)
	}
	// Remove only the process-local books to model reopening the retained
	// transcript; no provider effect or live external account is involved.
	work.mu.Lock()
	delete(work.invocations, dispatch.command.WorkOriginID)
	delete(work.freshOrigins, dispatch.command.WorkOriginID)
	delete(work.plans, dispatch.command.WorkOriginID)
	delete(work.planCommands, dispatch.command.CommandID)
	work.mu.Unlock()
	journal.mu.Lock()
	delete(journal.intents, string(accepted.OperationID))
	journal.mu.Unlock()
	reopened, err := s.NewWorkDispatch(producer, seam.SurfaceEndpoint{EndpointID: "new-endpoint"}, dispatch.command)
	if err != nil {
		t.Fatal(err)
	}
	_, replay, err := reopened.Prepare(context.Background())
	if err != nil || replay == nil || replay.OperationID != accepted.OperationID || replay.ReceiptID != accepted.ReceiptID {
		t.Fatalf("cold exact acceptance was not retained: %+v %v", replay, err)
	}
	changed := dispatch.command
	changed.Stream = !changed.Stream
	changedDispatch, err := s.NewWorkDispatch(producer, dispatch.owner, changed)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = changedDispatch.Prepare(context.Background())
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.Code != seam.CodeConversationActionConflict {
		t.Fatalf("changed cold request was not refused: %v", err)
	}
	unknown := dispatch.command
	unknown.CommandID = seam.NewOpaqueID()
	unknownDispatch, err := s.NewWorkDispatch(producer, dispatch.owner, unknown)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = unknownDispatch.Prepare(context.Background())
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "work_replay_absence_unknown" {
		t.Fatalf("restored origin absence was treated as fresh: %v", err)
	}
}
