package conversation

import (
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// restartProfile is one data root with a parent conversation whose children
// are written the way an earlier process leaves them.
type restartProfile struct {
	root   string
	h      *homes.Homes
	s      *Store
	parent seam.ConversationCoordinate
	log    *slog.Logger // the log of each process restart opens; nil is the default log
}

type restartChild struct {
	admission seam.ChildAdmission
	accepted  seam.Accepted
	command   seam.WorkDispatchCommand
	resultID  seam.OpaqueID
}

var restartFixtureBinding = seam.WorkBindingIntent{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "route-type", VendorModelID: "model",
	ExecutionMode: seam.ExecutionModeOrdinary, CredentialReferenceID: "credential", CredentialSourceID: "credential-source", BillingLaneID: "lane"}

func newRestartProfile(t *testing.T, ctx context.Context) *restartProfile {
	t.Helper()
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	if err = s.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	parent, err := createRootWithTitleSource(ctx, "parent-agent", "Run owner", "manual")
	if err != nil {
		t.Fatal(err)
	}
	return &restartProfile{root: root, h: h, s: s, parent: parent}
}

// restart ends this process's child state and opens the same files again;
// with boot, the jobs left running are marked interrupted first, as a start of
// Gormlin does.
func (p *restartProfile) restart(t *testing.T, boot bool) {
	t.Helper()
	dropProcessChildState(t, p.s)
	if boot {
		if _, err := p.h.Jobs.MarkInterrupted(); err != nil {
			t.Fatal(err)
		}
	}
	p.s = NewStore(p.h, p.log)
	if err := p.s.EnableTranscriptFiles(filepath.Join(p.root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	if err := p.s.LoadChildOrigins(); err != nil {
		t.Fatal(err)
	}
}

func (p *restartProfile) producerIdentity(kind, resource string) seam.WorkProducerIdentity {
	return seam.WorkProducerIdentity{Kind: kind, ResourceID: seam.OpaqueID(resource), PrincipalID: "restart-principal",
		StandingAgentID: p.parent.StandingAgentID, ConversationID: p.parent.ConversationID}
}

func (p *restartProfile) producer(t *testing.T, ctx context.Context, identity seam.WorkProducerIdentity) *WorkProducer {
	t.Helper()
	producer, err := p.s.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	return producer
}

// admitChild saves an assignment enrolled with a parent selection and the
// admission of its one work invocation; withResult also retains the result.
func (p *restartProfile) admitChild(t *testing.T, ctx context.Context, producer seam.WorkProducerIdentity, title string, withResult bool) restartChild {
	t.Helper()
	child, err := createRootWithTitleSource(ctx, "worker-agent", title, "manual")
	if err != nil {
		t.Fatal(err)
	}
	admission := seam.ChildAdmission{SchemaVersion: seam.ChildAdmissionSchema, WorkOriginID: seam.NewOpaqueID(), CommandID: seam.NewOpaqueID(),
		OperationID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(), Producer: producer, ProducerRevision: 1,
		Source: p.parent, Destination: p.parent, Child: child, CreatedAt: time.Now().UTC()}
	create := seam.ChildCreateCommand{CommandID: admission.CommandID, ProducerRevision: 1, Source: p.parent, Destination: p.parent,
		ChildStandingAgentID: child.StandingAgentID, Title: title, Input: seam.TextContent("synthetic task")}
	binding := restartFixtureBinding
	delivery := &seam.WorkExecutionEnroll{WorkOriginID: admission.WorkOriginID, ProducerRevision: 1, ExpectedConfigRevision: 1, ParentBinding: &binding}
	if err = p.s.saveChildOrigin(childOriginRecord{Admission: admission, Command: canonicalChildCommand{ChildCreateCommand: create}, Delivery: delivery}); err != nil {
		t.Fatal(err)
	}
	cmd := seam.WorkDispatchCommand{CommandID: seam.NewOpaqueID(), WorkOriginID: admission.WorkOriginID, ProducerRevision: 1, ExpectedConfigRevision: 1, Target: child, Stream: true}
	accepted := seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: seam.NewOpaqueID(), CreatedAt: time.Now().UTC()},
		CommandID: cmd.CommandID, ConversationID: child.ConversationID, StandingAgentID: child.StandingAgentID, ConversationHeadID: child.HeadID,
		ExpectedConversationGeneration: child.Generation, MessageID: seam.NewOpaqueID(), MessageGeneration: 1, ReceiptID: seam.NewOpaqueID(), State: seam.AcceptanceAccepted}
	origin := seam.AcceptedOrigin{Kind: "work", AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: child.ConversationID},
		Work: &seam.AcceptedWorkOrigin{WorkOriginID: admission.WorkOriginID, OriginOperationID: admission.OperationID, InvocationID: seam.NewOpaqueID(), OriginKind: "child", Producer: producer}}
	raw, _ := json.Marshal(accepted)
	if _, err = p.s.transcriptFiles.AppendWorkAdmission(ctx, string(child.ConversationID), string(accepted.OperationID), int64(child.Generation), raw, origin, cmd); err != nil {
		t.Fatal(err)
	}
	if withResult {
		response := seam.TextContent("the task is done")
		result := seam.Result{Envelope: seam.Envelope{SchemaVersion: seam.SchemaResult, OperationID: accepted.OperationID, Causal: seam.Causal{CommandID: cmd.CommandID}, CreatedAt: time.Now().UTC()},
			ConversationID: child.ConversationID, StandingAgentID: child.StandingAgentID, MessageID: accepted.MessageID, MessageGeneration: 1,
			ReceiptID: accepted.ReceiptID, Outcome: seam.OutcomeCompleted, Response: &response}
		raw, _ = json.Marshal(result)
		if _, err = p.s.transcriptFiles.AppendResult(ctx, string(child.ConversationID), string(accepted.OperationID), int64(child.Generation), raw, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	return restartChild{admission: admission, accepted: accepted, command: cmd}
}

// deliver captures the child's retained result and publishes it to the
// parent, the way the work executor delivers a finished child's result.
func (p *restartProfile) deliver(t *testing.T, ctx context.Context, c *restartChild) {
	t.Helper()
	producer := p.capture(t, ctx, c)
	if _, err := p.s.PublishChildResult(ctx, producer, seam.ChildResultPublishCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1,
		ResultID: c.resultID, Parent: p.parent, ExpectedConfigRevision: 1, Binding: restartFixtureBinding}); err != nil {
		t.Fatalf("publish %s: %v", c.admission.WorkOriginID, err)
	}
}

// capture captures the child's retained result without publishing it, as a
// process that ended between the two leaves it.
func (p *restartProfile) capture(t *testing.T, ctx context.Context, c *restartChild) *WorkProducer {
	t.Helper()
	producer := p.producer(t, ctx, c.admission.Producer)
	source := seam.ChildResultSource{Kind: childSourceProvider, OperationID: c.accepted.OperationID, ReceiptID: c.accepted.ReceiptID}
	obs, err := p.s.CaptureChildResult(ctx, producer, seam.ChildResultCaptureCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1,
		ChildWorkOriginID: c.admission.WorkOriginID, Source: source})
	if err != nil {
		t.Fatalf("capture %s: %v", c.admission.WorkOriginID, err)
	}
	c.resultID = obs.ResultID
	return producer
}
