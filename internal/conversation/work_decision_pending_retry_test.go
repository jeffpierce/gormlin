package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A decision whose transcript write failed answers the next call with its
// command id, also when that call's request differs from the decided one: the
// kept claim is resumed under the decided request, and nothing is compared.
func TestPendingWorkDecisionAnswersAChangedRetry(t *testing.T) {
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
	if err != nil || replay == nil || replay.OperationID != accepted.OperationID || replay.State != seam.AcceptanceRejected {
		t.Fatalf("changed retry did not get the pending decision: %+v %v", replay, err)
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
