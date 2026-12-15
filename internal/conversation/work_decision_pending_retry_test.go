package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestPendingWorkDecisionSurvivesAChangedRetry(t *testing.T) {
	s, producer, dispatch, send, accepted := workStopFixture(t)
	accepted.State = seam.AcceptanceRejected
	accepted.Error = &seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "synthetic refusal"}
	if _, _, err := dispatch.RecordWorkDecision(failDecisionAppend{context.Background()}, send, accepted, seam.OutcomeFailed); err == nil {
		t.Fatal("injected append failure was hidden")
	}
	changed := dispatch.command
	changed.Stream = !changed.Stream
	retry, err := s.NewWorkDispatch(producer, dispatch.owner, changed)
	if err != nil {
		t.Fatal(err)
	}
	ctx, saves := seam.WithWorkDecisionSaves(context.Background())
	_, replay, err := retry.Prepare(ctx)
	if replay != nil || admissionErrorCause(err) != "command_identity_conflict" {
		t.Fatalf("changed retry got the pending decision: %+v %v", replay, err)
	}
	if _, saved := saves.SavedFor(accepted.OperationID); saved {
		t.Fatal("changed retry wrote the decision")
	}
	_, replay, err = dispatch.Prepare(ctx)
	if err != nil || replay == nil || replay.OperationID != accepted.OperationID || replay.State != seam.AcceptanceRejected {
		t.Fatalf("original retry did not get the pending decision: %+v %v", replay, err)
	}
	if _, saved := saves.SavedFor(accepted.OperationID); !saved {
		t.Fatal("the call that wrote the pending decision did not say so")
	}
	work.mu.Lock()
	pending := work.pendingDecisions[changed.CommandID]
	work.mu.Unlock()
	if pending != nil {
		t.Fatal("the decision stayed pending after it was written")
	}
}
