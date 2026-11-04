package dag

import (
	"context"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A result captured in an earlier boot has a provider_result source whose
// invocation this process never held. The retained result must still qualify
// and be effective, or the Jobs view shows no Result after every restart.
func TestPriorBootProviderResultQualifies(t *testing.T) {
	s := &Store{conversations: &conversation.Store{}, log: slog.Default()}
	id := seam.WorkProducerIdentity{Kind: producerKind, ResourceID: "run-prior-boot"}
	obs := seam.ChildResultObservation{ResultID: "r1", Outcome: seam.OutcomeCompleted,
		Source: seam.ChildResultSource{Kind: "provider_result", OperationID: "op-from-earlier-boot", ReceiptID: "rc"}}
	ok, err := s.qualifiesSource(context.Background(), id, "origin-prior-boot", obs)
	if err != nil || !ok {
		t.Fatalf("qualifies = %v, %v; want true", ok, err)
	}
	ok, err = s.effectiveSource(context.Background(), id, "origin-prior-boot", obs)
	if err != nil || !ok {
		t.Fatalf("effective = %v, %v; want true", ok, err)
	}
}
