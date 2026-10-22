package dag

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/contracts/catalog"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/credentialclass"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type workspaceDAGFixture struct {
	l          *ledger.Ledger
	c          *conversation.Store
	cfg        *config.Authority
	d          *Store
	m          *message.Authority
	endpoint   seam.SurfaceEndpoint
	attachment seam.AttachmentCoordinate
	route      seam.ConversationCoordinate
	binding    seam.OpaqueID
}

func newWorkspaceDAGFixture(t *testing.T) *workspaceDAGFixture {
	t.Helper()
	ctx := context.Background()
	l, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "workspace.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	if _, _, err = l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	state, binding := canaryProviderState(t)
	seed := config.Defaults().WithDataRoot(t.TempDir())
	seed.Providers = &state
	cfg, err := config.OpenAuthority(ctx, l, seed, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cfg.Close)
	c := conversation.NewStore(l, nil)
	c.SetStandingAgentAuthority(cfg)
	c.SetWorkDispatchValidator(cfg.ValidateWorkDispatch)
	route, err := c.EnsureStandingRoute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ep, err := c.OpenEndpoint(ctx, "workspace-fixture-host")
	if err != nil {
		t.Fatal(err)
	}
	if err = c.RegisterEndpointProcess(ctx, ep, seam.HostProcessIdentity{MachineID: "fixture", PID: 12345, CreationToken: "fixture-start"}); err != nil {
		t.Fatal(err)
	}
	opened, err := c.ResumeConversation(ctx, seam.ResumeConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: ep}, ConversationID: route.Target.ConversationID})
	if err != nil {
		t.Fatal(err)
	}
	m := message.New(message.Config{WorkspaceRoot: t.TempDir(), ReadConversationWorkspace: c, ReadAdmissionConfig: func(ctx context.Context) (seam.ConfigRevision, seam.GeneralSettings, error) {
		view, e := cfg.ReadConfig(ctx)
		return seam.ConfigRevisionInt(int64(view.Revision)), view.General, e
	}})
	t.Cleanup(m.Close)
	d, err := NewStore(StoreConfig{Ledger: l, Conversations: c, Configuration: cfg, Lifetime: ctx, ResolveWorkspace: m.ResolveWorkspaceSelection})
	if err != nil {
		t.Fatal(err)
	}
	return &workspaceDAGFixture{l: l, c: c, cfg: cfg, d: d, m: m, endpoint: ep, route: route.Target, binding: binding,
		attachment: seam.AttachmentCoordinate{Endpoint: ep, AttachmentID: opened.Attachment.AttachmentID, AttachmentRevision: opened.Attachment.Revision, ConversationID: route.Target.ConversationID}}
}

func (f *workspaceDAGFixture) command(t *testing.T) seam.DAGCreateCommand {
	t.Helper()
	view, err := f.cfg.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return seam.DAGCreateCommand{AttachmentCoordinate: f.attachment, CommandID: seam.NewOpaqueID(), ExpectedHeadID: f.route.HeadID, ExpectedGeneration: f.route.Generation,
		ExpectedConfigRevision: view.Revision, ParentBindingID: f.binding, Definition: seam.DAGDefinition{Title: "workspace inheritance", Tasks: []seam.DAGTaskSpec{
			{Key: "first", Title: "first", StandingAgentID: f.route.StandingAgentID, ModelBindingID: f.binding, Instructions: "controlled first"},
			{Key: "later", Title: "later", StandingAgentID: f.route.StandingAgentID, ModelBindingID: f.binding, Instructions: "controlled later", DependsOn: []string{"first"}},
		}}}
}

func (f *workspaceDAGFixture) agentCommand(t *testing.T, selected seam.AcceptedWorkspace) seam.DAGCreateCommand {
	t.Helper()
	ctx := context.Background()
	cmd := f.command(t)
	view, err := f.cfg.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	model, err := catalog.FirstBinding()
	if err != nil {
		t.Fatal(err)
	}
	coordinate := model.Coordinate
	a := seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: seam.NewOpaqueID(), ConfigRevision: seam.ConfigRevisionInt(int64(view.Revision))},
		CommandID: seam.NewOpaqueID(), ConversationID: f.route.ConversationID, StandingAgentID: f.route.StandingAgentID, ConversationHeadID: f.route.HeadID,
		ExpectedConversationGeneration: f.route.Generation, MessageID: seam.NewOpaqueID(), MessageGeneration: 1, ReceiptID: seam.NewOpaqueID(), State: seam.AcceptanceAccepted, SelectedBinding: coordinate, Workspace: &selected}
	origin := seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: f.attachment}
	seedAgentCaller(t, f.l, f.c, a, origin)
	cmd.AttachmentCoordinate = seam.AttachmentCoordinate{Endpoint: f.endpoint, ConversationID: f.route.ConversationID}
	cmd.Agent = &seam.DAGAgentSubmission{Actor: seam.LiveControlActor{OperationID: a.OperationID, ToolCallID: "agent-jobs-tool", PrincipalID: f.endpoint.PrincipalID,
		StandingAgentID: a.StandingAgentID, ConfigRevision: a.ConfigRevision, Origin: origin}, RequestDigest: strings.Repeat("a", 64)}
	return cmd
}

func (f *workspaceDAGFixture) general(t *testing.T, path string) {
	t.Helper()
	view, err := f.cfg.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.cfg.ApplyConfig(context.Background(), seam.ConfigApplyCommand{CommandID: seam.NewOpaqueID(), ExpectedRevision: view.Revision, Source: "controlled workspace drift",
		Patch: seam.ConfigPatch{General: &seam.GeneralPatch{WorkspaceRoot: &path}}})
	if err != nil {
		t.Fatal(err)
	}
}

func (f *workspaceDAGFixture) selector(t *testing.T, path string) {
	t.Helper()
	selected, err := f.c.ReadConversationWorkspace(context.Background(), f.route.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.c.SetConversationWorkspace(context.Background(), seam.SetConversationWorkspaceCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: f.endpoint},
		AttachmentID: f.attachment.AttachmentID, ExpectedAttachmentRevision: f.attachment.AttachmentRevision, ConversationID: f.route.ConversationID,
		ExpectedWorkspaceRevision: selected.Revision, Path: path})
	if err != nil {
		t.Fatal(err)
	}
}

func (f *workspaceDAGFixture) view(t *testing.T, run seam.OpaqueID) *seam.DAGRunSnapshot {
	t.Helper()
	view, err := f.d.QueryDAG(context.Background(), seam.DAGQuery{Endpoint: f.endpoint, RunID: run})
	if err != nil || view.Run == nil {
		t.Fatalf("query: %+v %v", view, err)
	}
	return view.Run
}

func (f *workspaceDAGFixture) accept(t *testing.T, p *conversation.WorkProducer, child seam.DAGAttemptSnapshot, target seam.ConversationCoordinate, seq uint64, previous, rollover seam.OpaqueID) *chainFixture {
	t.Helper()
	ctx := context.Background()
	view, err := f.cfg.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	w, err := f.c.NewWorkDispatch(p, f.endpoint, seam.WorkDispatchCommand{CommandID: seam.NewOpaqueID(), WorkOriginID: child.WorkOriginID, ProducerRevision: 1, Target: target,
		ExpectedConfigRevision: view.Revision, Sequence: seq, PreviousOperationID: previous, RolloverCommandID: rollover})
	if err != nil {
		t.Fatal(err)
	}
	cmd, _, err := w.Prepare(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, selected, err := f.m.ResolveWorkspaceSelection(ctx, target.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	model, err := catalog.FirstBinding()
	if err != nil {
		t.Fatal(err)
	}
	coordinate := model.Coordinate
	cmd.OperationID, cmd.TraceID = seam.NewOpaqueID(), seam.NewOpaqueID()
	a := seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: cmd.OperationID, TraceID: cmd.TraceID, ConfigRevision: seam.ConfigRevisionInt(int64(view.Revision)), CreatedAt: time.Now().UTC(),
		Causal: seam.Causal{CausalID: seam.NewOpaqueID(), ParentOperationID: &cmd.Origin.Work.OriginOperationID, CommandID: cmd.CommandID, ConversationID: cmd.ConversationID, MessageID: cmd.MessageID}},
		CommandID: cmd.CommandID, ConversationID: cmd.ConversationID, StandingAgentID: cmd.StandingAgentID, ConversationHeadID: cmd.ConversationHeadID, ExpectedConversationGeneration: cmd.ExpectedConversationGeneration,
		MessageID: cmd.MessageID, MessageGeneration: 1, ReceiptID: seam.NewOpaqueID(), State: seam.AcceptanceAccepted, SelectedBinding: coordinate, Input: &cmd.Input, Workspace: &selected}
	metadata, err := config.BindingMetadata(view.Config, coordinate)
	if err != nil {
		t.Fatal(err)
	}
	intent, err := config.WorkBindingIntentFor(view.Config, f.binding)
	if err != nil {
		t.Fatal(err)
	}
	qualification, known := credentialclass.Lookup(metadata.ConfiguredAuthSource)
	if !known {
		t.Fatal("controlled auth class unavailable")
	}
	a.ProviderSnapshot = &seam.AcceptedProviderSnapshot{Metadata: metadata, CredentialReferenceID: intent.CredentialReferenceID, CredentialGeneration: 1, EffectiveAuthClass: qualification.ExpectedAuthClass}
	if _, err = w.BeginWorkDispatch(ctx, cmd, a); err != nil {
		t.Fatal(err)
	}
	admission, err := f.c.ReadChildAdmission(ctx, p, child.WorkOriginID)
	if err != nil {
		t.Fatal(err)
	}
	return &chainFixture{l: f.l, s: f.c, p: p, identity: admission.Producer, endpoint: f.endpoint, child: admission, binding: coordinate, first: a}
}
