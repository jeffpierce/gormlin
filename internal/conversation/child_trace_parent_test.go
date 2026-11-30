package conversation

import (
	"context"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A child admitted under a unit (the spawning tool call) keeps that unit's
// trace and id durably, and the later work dispatch of the child reports
// them, so the executor's send joins the spawning trace.
func TestChildAdmissionKeepsTheSpawningTraceParent(t *testing.T) {
	s, parent, _ := rehomeFixture(t)
	oldAuthority := hub.standingAuthority()
	hub.setAuthority(config.NewAuthority(config.Defaults(), nil))
	t.Cleanup(func() { hub.setAuthority(oldAuthority) })
	s.SetWorkBindingValidator(func(context.Context, uint64, seam.WorkBindingIntent) error { return nil })
	identity := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: seam.NewOpaqueID(), PrincipalID: "fixture", ConversationID: parent.ConversationID, StandingAgentID: parent.StandingAgentID}
	producer, err := s.NewWorkProducer(context.Background(), identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	binding := seam.WorkBindingIntent{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary, CredentialReferenceID: "credential", CredentialSourceID: "source", BillingLaneID: "payer"}
	cmd := seam.ChildCreateCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, ExpectedConfigRevision: 1, Source: parent, Destination: parent, ChildStandingAgentID: seam.StandingAgentID, Binding: binding, Title: "Fixture", Input: seam.TextContent("fixture")}

	ctx, spawner := diag.StartUnit(context.Background(), slog.New(slog.DiscardHandler), diag.UnitSpec{Kind: "tool.call"})
	defer spawner.End(nil)
	admission, err := s.AdmitExecutableSelectionChild(ctx, producer, cmd, &binding, nil)
	if err != nil {
		t.Fatal(err)
	}
	if string(admission.TraceID) != spawner.TraceID() || admission.ParentUnitID != spawner.UnitID() {
		t.Fatalf("admission trace=%s parent=%s; want %s/%s", admission.TraceID, admission.ParentUnitID, spawner.TraceID(), spawner.UnitID())
	}
	dispatch := &WorkDispatch{store: s, producer: producer, command: seam.WorkDispatchCommand{WorkOriginID: admission.WorkOriginID}}
	traceID, parentUnitID, ok := dispatch.WorkTraceParent(context.Background())
	if !ok || string(traceID) != spawner.TraceID() || parentUnitID != spawner.UnitID() {
		t.Fatalf("dispatch trace parent = %s/%s ok=%v; want %s/%s", traceID, parentUnitID, ok, spawner.TraceID(), spawner.UnitID())
	}
}
