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

// A completed closeout of a context rollover whose successor result did not
// survive the restart is a handoff, not the task's result: the live rule
// holds across the gap.
func TestPriorBootRolloverCloseoutIsNotEffective(t *testing.T) {
	s := &Store{conversations: &conversation.Store{}, log: slog.Default(),
		hasRollover: func(op seam.OpaqueID) bool { return op == "op-closeout" }}
	id := seam.WorkProducerIdentity{Kind: producerKind, ResourceID: "run-prior-boot"}
	closeout := seam.ChildResultObservation{ResultID: "r1", Outcome: seam.OutcomeCompleted,
		Source: seam.ChildResultSource{Kind: "provider_result", OperationID: "op-closeout", ReceiptID: "rc"}}
	if ok, err := s.effectiveSource(context.Background(), id, "origin-2", closeout); err != nil || ok {
		t.Fatalf("rollover closeout effective = %v, %v; want false", ok, err)
	}
	final := closeout
	final.Source.OperationID = "op-final"
	if ok, err := s.effectiveSource(context.Background(), id, "origin-2", final); err != nil || !ok {
		t.Fatalf("ordinary result effective = %v, %v; want true", ok, err)
	}
}
