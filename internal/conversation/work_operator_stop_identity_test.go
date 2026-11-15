package conversation

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestWorkOperatorStopRejectsAnotherProducer(t *testing.T) {
	origin := seam.NewOpaqueID()
	owner := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: "owner", ConversationID: "parent", StandingAgentID: "agent"}
	other := owner
	other.ResourceID = "other"
	work.mu.Lock()
	work.stops[origin] = workStopEntry{receipt: seam.WorkOperatorStopReceipt{WorkOriginID: origin, Producer: owner}}
	work.mu.Unlock()
	t.Cleanup(func() {
		work.mu.Lock()
		delete(work.stops, origin)
		work.mu.Unlock()
	})
	got, err := readWorkOperatorStopForIdentity(context.Background(), other, origin)
	var typed seam.TypedError
	if got != nil || !errors.As(err, &typed) || typed.UnderlyingCause.Type != "child_result_producer_mismatch" {
		t.Fatalf("other producer received retained stop: %+v, %v", got, err)
	}
}
