package dag

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/contracts/catalog"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Controlled durable records exercise the shared reader, not a live provider.
type chainFixture struct {
	l        *ledger.Ledger
	s        *conversation.Store
	p        *conversation.WorkProducer
	identity seam.WorkProducerIdentity
	endpoint seam.SurfaceEndpoint
	child    seam.ChildAdmission
	binding  seam.BindingCoordinate
	first    seam.Accepted
	rollover seam.ContextRollover
}

func newChainFixture(t *testing.T) *chainFixture {
	t.Helper()
	ctx := context.Background()
	l, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "qualified-work.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	if _, _, err = l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	state, _ := canaryProviderState(t)
	seed := config.Defaults().WithDataRoot(t.TempDir())
	seed.Providers = &state
	authority, err := config.OpenAuthority(ctx, l, seed, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(authority.Close)
	s := conversation.NewStore(l, nil)
	s.SetStandingAgentAuthority(authority)
	route, err := s.EnsureStandingRoute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := s.OpenEndpoint(ctx, "chain-fixture-host")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.RegisterEndpointProcess(ctx, endpoint, seam.HostProcessIdentity{MachineID: "fixture", PID: 12345, CreationToken: "fixture-start"}); err != nil {
		t.Fatal(err)
	}
	identity := seam.WorkProducerIdentity{Kind: "dag.run", ResourceID: "fixture-run", PrincipalID: endpoint.PrincipalID, StandingAgentID: route.Target.StandingAgentID, ConversationID: route.Target.ConversationID}
	p, err := s.NewWorkProducer(ctx, identity, func(context.Context, *ledger.WriteTx, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	model, err := catalog.FirstBinding()
	if err != nil {
		t.Fatal(err)
	}
	b := model.Coordinate
	intent := seam.WorkBindingIntent{ModelBindingID: b.ModelBindingID, AccountID: b.AccountID, RouteInstanceID: b.RouteInstanceID, RouteTypeID: b.RouteTypeID, VendorModelID: b.VendorModelID, ExecutionMode: b.ExecutionMode,
		CredentialReferenceID: "fixture-reference", CredentialSourceID: "fixture-source", BillingLaneID: "fixture-lane"}
	s.SetWorkBindingValidator(func(context.Context, *ledger.WriteTx, uint64, seam.WorkBindingIntent) error { return nil })
	s.SetWorkDispatchValidator(func(context.Context, *ledger.WriteTx, uint64, seam.WorkBindingIntent, seam.Accepted) error {
		return nil
	})
	child, err := s.AdmitExecutableChild(ctx, p, seam.ChildCreateCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, Source: route.Target, Destination: route.Target, ChildStandingAgentID: route.Target.StandingAgentID, Binding: intent, ExpectedConfigRevision: 1, Title: "controlled chain", Input: seam.TextContent("controlled input"), Upstream: &seam.UpstreamWorkCoordinate{RunID: "fixture-run", TaskID: "fixture-task", AttemptID: "fixture-attempt"}}, intent)
	if err != nil {
		t.Fatal(err)
	}
	return &chainFixture{l: l, s: s, p: p, identity: identity, endpoint: endpoint, child: child, binding: b}
}

func (f *chainFixture) accept(t *testing.T, target seam.ConversationCoordinate, sequence uint64, previous, rollover seam.OpaqueID, rebase bool) seam.Accepted {
	t.Helper()
	ctx := context.Background()
	w, err := f.s.NewWorkDispatch(f.p, f.endpoint, seam.WorkDispatchCommand{CommandID: seam.NewOpaqueID(), WorkOriginID: f.child.WorkOriginID, ProducerRevision: 1, Target: target, ExpectedConfigRevision: 1, Sequence: sequence, PreviousOperationID: previous, RolloverCommandID: rollover})
	if err != nil {
		t.Fatal(err)
	}
	cmd, prior, err := w.Prepare(ctx)
	if err != nil || prior != nil {
		t.Fatalf("prepare: %v prior=%v", err, prior)
	}
	if rebase {
		current, e := f.s.ReadConversationCoordinate(ctx, target.ConversationID)
		if e != nil {
			t.Fatal(e)
		}
		cmd.ConversationHeadID, cmd.ExpectedConversationGeneration = current.HeadID, current.Generation
	}
	cmd.OperationID, cmd.TraceID = seam.NewOpaqueID(), seam.NewOpaqueID()
	stamp := time.Now().UTC()
	a := seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: cmd.OperationID, TraceID: cmd.TraceID, ConfigRevision: seam.ConfigRevisionInt(1), CreatedAt: stamp,
		Causal: seam.Causal{CausalID: seam.NewOpaqueID(), ParentOperationID: &cmd.Origin.Work.OriginOperationID, CommandID: cmd.CommandID, ConversationID: cmd.ConversationID, MessageID: cmd.MessageID}},
		CommandID: cmd.CommandID, ConversationID: cmd.ConversationID, ConversationHeadID: cmd.ConversationHeadID, ExpectedConversationGeneration: cmd.ExpectedConversationGeneration, StandingAgentID: cmd.StandingAgentID,
		MessageID: cmd.MessageID, MessageGeneration: cmd.MessageGeneration, ReceiptID: seam.NewOpaqueID(), State: seam.AcceptanceAccepted, SelectedBinding: f.binding, Input: &cmd.Input}
	if _, err = w.BeginWorkDispatch(ctx, cmd, a); err != nil {
		t.Fatal(err)
	}
	if sequence <= 1 {
		f.first = a
	}
	return a
}

func (f *chainFixture) finish(t *testing.T, a seam.Accepted, outcome seam.Outcome, text string) {
	t.Helper()
	ctx := context.Background()
	stamp := time.Now().UTC()
	env := a.Envelope
	env.SchemaVersion = seam.SchemaResult
	env.CreatedAt = stamp
	content := seam.TextContent(text)
	result := seam.Result{Envelope: env, StandingAgentID: a.StandingAgentID, ConversationID: a.ConversationID, MessageID: a.MessageID, MessageGeneration: a.MessageGeneration,
		Outcome: outcome, Response: &content, ReceiptID: a.ReceiptID, ConversationHeadID: a.ConversationHeadID, ConversationGeneration: a.ExpectedConversationGeneration, ActualBinding: &f.binding}
	rec := seam.Receipt{Envelope: env, ReceiptID: a.ReceiptID, CommandID: a.CommandID, Outcome: outcome, ActualBinding: &f.binding, Timing: seam.Timing{TerminalAt: &stamp}}
	rec.SchemaVersion = seam.SchemaReceipt
	if outcome == seam.OutcomeCompleted {
		if _, err := f.s.CommitCompleted(ctx, result, rec, *a.Input); err != nil {
			t.Fatal(err)
		}
	} else {
		result.Error = &seam.TypedError{Code: seam.CodeCancelled, Phase: seam.PhaseCancellation, Message: "controlled terminal"}
		rec.Error = result.Error
		if err := f.s.RecordTerminal(ctx, rec, result); err != nil {
			t.Fatal(err)
		}
	}
}

func (f *chainFixture) handoff(t *testing.T) seam.ContextRollover {
	t.Helper()
	ctx := context.Background()
	a := f.first
	start := seam.ContextRolloverStart{CommandID: seam.NewOpaqueID(), Attachment: seam.AttachmentCoordinate{Endpoint: f.endpoint, ConversationID: a.ConversationID}, ExpectedHeadID: a.ConversationHeadID, ExpectedGeneration: a.ExpectedConversationGeneration,
		SourceOperationID: a.OperationID, Trigger: "keyframe-prompted", SourceDigest: "controlled-source", PreparedSession: "controlled summary", PreparedHandoff: "continue existing worker", Scope: &seam.PalaceBootstrapScope{Sessions: "fixture", Handoff: "fixture"}, Writer: seam.WriterStamp{Kind: seam.WriterKindWork, Principal: string(a.StandingAgentID), OperationID: string(a.OperationID)}}
	if _, err := f.s.BeginContextRollover(ctx, start); err != nil {
		t.Fatal(err)
	}
	f.finish(t, a, seam.OutcomeCompleted, "handoff closeout")
	if _, err := f.s.RetainContextRolloverHandoff(ctx, seam.ContextRolloverCommit{CommandID: start.CommandID, SessionMemoryRef: "fixture:1", HandoffMemoryRef: "fixture:2", Bootstrap: "controlled bootstrap"}); err != nil {
		t.Fatal(err)
	}
	r, err := f.s.CommitContextRollover(ctx, start.CommandID)
	if err != nil {
		t.Fatal(err)
	}
	f.rollover = r
	return r
}

func (f *chainFixture) capture(t *testing.T, a seam.Accepted) seam.ChildResultObservation {
	t.Helper()
	obs, err := f.s.CaptureChildResult(context.Background(), f.p, seam.ChildResultCaptureCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, ChildWorkOriginID: f.child.WorkOriginID, Source: seam.ChildResultSource{Kind: "provider_result", OperationID: a.OperationID, ReceiptID: a.ReceiptID}})
	if err != nil {
		t.Fatal(err)
	}
	return obs
}
