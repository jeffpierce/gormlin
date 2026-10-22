package dag

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usage"
)

// Source94 accepted a committed worker successor, then rejected its exec at
// job-source qualification because that consumer read only invocation one.
// This protects the durable provenance boundary; it starts no OS process.
func TestJobSourceQualifiesExactCommittedSuccessor(t *testing.T) {
	ctx := context.Background()
	f, choice, metadata := newJobSourceChain(t)
	first := acceptJobSourceInvocation(t, f, f.child.Child, 1, "", "", choice, metadata)
	firstProducer := retainJobSourceTool(t, f, first, choice, metadata)
	r := f.handoff(t)
	next := acceptJobSourceInvocation(t, f, *r.Successor, 2, first.OperationID, r.CommandID, choice, metadata)
	producer := retainJobSourceTool(t, f, next, choice, metadata)
	qualified, parent, err := f.s.QualifyJobProducer(ctx, producer)
	if err != nil {
		t.Fatalf("actual successor exec producer refused: %v", err)
	}
	if !reflect.DeepEqual(qualified, producer) || parent.OperationID != next.OperationID || parent.CommandID != next.CommandID ||
		parent.ReceiptID != next.ReceiptID || parent.UsageAttemptID != producer.UsageAttemptID ||
		parent.Conversation.ConversationID != next.ConversationID || parent.Conversation.HeadID != next.ConversationHeadID ||
		parent.Conversation.Generation != next.ExpectedConversationGeneration || parent.ParentWorkOriginID == nil ||
		*parent.ParentWorkOriginID != f.child.WorkOriginID || parent.RouteModel == nil || *parent.RouteModel != choice ||
		parent.Binding != (seam.WorkBindingIntent{}) {
		t.Fatalf("successor job source substituted coordinates: %+v", parent)
	}
	// Original history stays explicitly original even while the successor runs.
	original, err := f.s.ReadWorkInvocation(ctx, f.p, f.child.WorkOriginID)
	if err != nil || original.Accepted.OperationID != first.OperationID || original.Sequence != 1 || original.Result == nil {
		t.Fatalf("original lookup no longer preserves the closeout: %+v %v", original, err)
	}
	_, oldParent, err := f.s.QualifyJobProducer(ctx, firstProducer)
	if err != nil || oldParent.OperationID != first.OperationID || oldParent.Conversation.ConversationID != first.ConversationID {
		t.Fatalf("exact historical producer was replaced by latest: %+v %v", oldParent, err)
	}
	for _, alter := range []struct {
		name string
		edit func(*seam.JobProducer)
	}{
		{"other usage operation", func(p *seam.JobProducer) { p.UsageAttemptID = firstProducer.UsageAttemptID }},
		{"unstarted tool", func(p *seam.JobProducer) { p.ToolCallID = "no-durable-tool-start" }},
		{"wrong principal", func(p *seam.JobProducer) { p.PrincipalID = "other-principal" }},
		{"wrong config", func(p *seam.JobProducer) { p.ConfigRevision = seam.ConfigRevisionInt(2) }},
	} {
		t.Run(alter.name, func(t *testing.T) {
			bad := producer
			alter.edit(&bad)
			if _, _, err := f.s.QualifyJobProducer(ctx, bad); err == nil {
				t.Fatal("successor selection bypassed retained job-source qualification")
			}
		})
	}
	read, err := f.l.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	var jobs int
	if err := read.QueryRow(ctx, "SELECT count(*) FROM command_jobs").Scan(&jobs); err != nil || jobs != 0 {
		t.Fatalf("provenance query admitted a command: count=%d err=%v", jobs, err)
	}
}

func newJobSourceChain(t *testing.T) (*chainFixture, seam.RouteModelCoordinate, seam.UsageBindingMetadata) {
	t.Helper()
	ctx := context.Background()
	f := newChainFixture(t)
	read, err := f.l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := config.ReadRevisionTx(ctx, read, 1)
	read.Rollback()
	if err != nil {
		t.Fatal(err)
	}
	binding, err := config.WorkBindingIntentFor(saved.Config, f.binding.ModelBindingID)
	if err != nil {
		t.Fatal(err)
	}
	choice := seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{
		AccountID: binding.AccountID, RouteInstanceID: binding.RouteInstanceID, RouteTypeID: binding.RouteTypeID,
		RouteGeneration: f.binding.RouteGeneration, CredentialReference: binding.CredentialReferenceID,
		CredentialGeneration: 7, BillingLaneID: binding.BillingLaneID, VendorModelID: binding.VendorModelID,
		ExecutionMode: binding.ExecutionMode, ConfigurationRevision: 1, ObservationID: "controlled-model-observation",
	}, ObservationAt: time.Now().UTC()}
	metadata, err := config.RouteModelMetadata(saved.Config, choice.RouteModelIntent)
	if err != nil {
		t.Fatal(err)
	}
	f.s.SetWorkRouteModelValidators(func(context.Context, *ledger.WriteTx, uint64, seam.RouteModelCoordinate) error { return nil },
		func(context.Context, *ledger.WriteTx, uint64, seam.RouteModelCoordinate, seam.Accepted) error {
			return nil
		})
	f.child, err = f.s.AdmitExecutableSelectionChild(ctx, f.p, seam.ChildCreateCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1,
		Source: f.child.Source, Destination: f.child.Destination, ChildStandingAgentID: f.child.Child.StandingAgentID,
		RouteModel: &choice, ExpectedConfigRevision: 1, Title: "controlled successor command", Input: seam.TextContent("controlled input"),
		Upstream: &seam.UpstreamWorkCoordinate{RunID: "fixture-run", TaskID: "fixture-task", AttemptID: "fixture-attempt"}}, nil, &choice)
	if err != nil {
		t.Fatal(err)
	}
	f.binding = choice.BindingProjection()
	return f, choice, metadata
}

func acceptJobSourceInvocation(t *testing.T, f *chainFixture, target seam.ConversationCoordinate, sequence uint64, previous, rollover seam.OpaqueID, choice seam.RouteModelCoordinate, metadata seam.UsageBindingMetadata) seam.Accepted {
	t.Helper()
	ctx := context.Background()
	w, err := f.s.NewWorkDispatch(f.p, f.endpoint, seam.WorkDispatchCommand{CommandID: seam.NewOpaqueID(), WorkOriginID: f.child.WorkOriginID,
		ProducerRevision: 1, Target: target, ExpectedConfigRevision: 1, Sequence: sequence, PreviousOperationID: previous, RolloverCommandID: rollover})
	if err != nil {
		t.Fatal(err)
	}
	cmd, prior, err := w.Prepare(ctx)
	if err != nil || prior != nil {
		t.Fatalf("prepare: %v prior=%v", err, prior)
	}
	cmd.OperationID, cmd.TraceID = seam.NewOpaqueID(), seam.NewOpaqueID()
	a := seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: cmd.OperationID, TraceID: cmd.TraceID,
		ConfigRevision: seam.ConfigRevisionInt(1), CreatedAt: time.Now().UTC(), Causal: seam.Causal{CausalID: seam.NewOpaqueID(), ParentOperationID: &cmd.Origin.Work.OriginOperationID,
			CommandID: cmd.CommandID, ConversationID: cmd.ConversationID, MessageID: cmd.MessageID}},
		CommandID: cmd.CommandID, ConversationID: cmd.ConversationID, ConversationHeadID: cmd.ConversationHeadID, ExpectedConversationGeneration: cmd.ExpectedConversationGeneration,
		StandingAgentID: cmd.StandingAgentID, MessageID: cmd.MessageID, MessageGeneration: cmd.MessageGeneration, ReceiptID: seam.NewOpaqueID(), State: seam.AcceptanceAccepted,
		SelectedBinding: choice.BindingProjection(), SelectedRouteModel: &choice, Input: &cmd.Input,
		ProviderSnapshot: &seam.AcceptedProviderSnapshot{Metadata: metadata, CredentialReferenceID: choice.CredentialReference, CredentialGeneration: choice.CredentialGeneration}}
	if _, err = w.BeginWorkDispatch(ctx, cmd, a); err != nil {
		t.Fatal(err)
	}
	if sequence == 1 {
		f.first = a
	}
	return a
}

func retainJobSourceTool(t *testing.T, f *chainFixture, a seam.Accepted, choice seam.RouteModelCoordinate, metadata seam.UsageBindingMetadata) seam.JobProducer {
	t.Helper()
	ctx := context.Background()
	read, err := f.l.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var raw string
	err = read.QueryRow(ctx, "SELECT origin_json FROM dispatch_intents WHERE operation_id=?", a.OperationID).Scan(&raw)
	read.Close()
	var wrapper struct {
		Origin   seam.AcceptedOrigin  `json:"origin"`
		Endpoint seam.SurfaceEndpoint `json:"endpoint"`
	}
	if err != nil || json.Unmarshal([]byte(raw), &wrapper) != nil {
		t.Fatal("accepted provenance unavailable", err)
	}
	wrapper.Origin.Endpoint = wrapper.Endpoint
	p := seam.JobProducer{PrincipalID: f.identity.PrincipalID, HostID: f.endpoint.HostID, Kind: "work", ConversationID: a.ConversationID,
		StandingAgentID: a.StandingAgentID, OperationID: a.OperationID, UsageAttemptID: seam.NewOpaqueID(), ToolCallID: seam.NewOpaqueID(), ConfigRevision: a.ConfigRevision, Origin: &wrapper.Origin}
	attribution := seam.UsageAttribution{AttemptID: p.UsageAttemptID, OperationID: a.OperationID, TraceID: a.TraceID, CommandID: a.CommandID,
		MessageID: a.MessageID, MessageGeneration: a.MessageGeneration, ConversationID: a.ConversationID, HeadID: a.ConversationHeadID,
		Generation: a.ExpectedConversationGeneration, StandingAgentID: a.StandingAgentID, DispatchOrdinal: 1,
		RequestedBinding: a.SelectedBinding, SelectedBinding: a.SelectedBinding, SelectedRouteModel: &choice,
		Metadata: metadata, CredentialReferenceID: choice.CredentialReference, CredentialGeneration: choice.CredentialGeneration,
		ConfigRevision: a.ConfigRevision, SourceReceiptID: a.ReceiptID, AdmittedAt: time.Now().UTC()}
	if err := usage.NewStore(f.l, nil).BeginAttempt(ctx, attribution); err != nil {
		t.Fatal(err)
	}
	event := seam.StreamEvent{Envelope: a.Envelope, EventType: seam.StreamToolStarted,
		Delta: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolUse,
			ToolCall: &seam.ToolCall{ID: p.ToolCallID, Name: "exec", Arguments: json.RawMessage(`{"command":"controlled command","runtime":"pwsh","background":false}`)}}}}}
	event.SchemaVersion = seam.SchemaStreamEvent
	body, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.AppendFrame(ctx, seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: a.ConversationID},
		OperationID: a.OperationID, SchemaVersion: seam.SchemaStreamEvent, EventKey: "stream:exec-start", Payload: body}); err != nil {
		t.Fatal(err)
	}
	return p
}
