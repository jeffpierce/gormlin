package dag

import (
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (f *retryFixture) acceptAgentSubmissionCaller() (seam.LiveControlActor, *seam.RouteModelCoordinate, seam.ConversationCoordinate) {
	t := f.t
	t.Helper()
	_, origin := f.admit("task")
	var admission seam.ChildAdmission
	if err := f.s.read(f.run, func(r *runDoc) error {
		_, attempt := r.attemptByOrigin(origin)
		if attempt == nil || attempt.Admission == nil {
			t.Fatal("accepted child admission missing")
		}
		admission = *attempt.Admission
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	producer := f.producer()
	command, err := f.s.conversations.PrepareWorkExecutionPlan(f.ctx, producer, seam.WorkExecutionPlanRequest{
		WorkOriginID: origin, ProducerRevision: admission.ProducerRevision, Target: admission.Child,
		ExpectedConfigRevision: admission.ConfigRevision,
	})
	if err != nil {
		t.Fatalf("prepare accepted caller invocation: %v", err)
	}
	dispatch, err := f.s.conversations.NewWorkDispatch(producer, f.endpoint, command)
	if err != nil {
		t.Fatal(err)
	}
	send, _, err := dispatch.Prepare(f.ctx)
	if err != nil {
		t.Fatalf("prepare send: %v", err)
	}
	selected := admission.RouteModel
	if selected == nil {
		t.Fatal("accepted route model missing")
	}
	metadata, err := config.RouteModelMetadata(f.auth.Current().Config, selected.RouteModelIntent)
	if err != nil {
		t.Fatalf("provider route metadata: %v", err)
	}
	accepted := seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: seam.NewOpaqueID(),
		CreatedAt: time.Now().UTC(), ConfigRevision: seam.ConfigRevisionInt(int64(selected.ConfigurationRevision))},
		ReceiptID: seam.NewOpaqueID(), CommandID: command.CommandID, ConversationID: command.Target.ConversationID,
		StandingAgentID: command.Target.StandingAgentID, ConversationHeadID: command.Target.HeadID,
		ExpectedConversationGeneration: command.Target.Generation, MessageID: send.MessageID, MessageGeneration: send.MessageGeneration,
		State: seam.AcceptanceAccepted, SelectedBinding: selected.BindingProjection(), SelectedRouteModel: selected,
		ProviderSnapshot: &seam.AcceptedProviderSnapshot{Metadata: metadata, CredentialReferenceID: selected.CredentialReference,
			CredentialGeneration: selected.CredentialGeneration}}
	if _, err := dispatch.BeginWorkDispatch(f.ctx, send, accepted); err != nil {
		t.Fatalf("record accepted caller invocation: %v", err)
	}
	actor := seam.LiveControlActor{OperationID: accepted.OperationID, ToolCallID: "child-submit",
		PrincipalID: f.endpoint.PrincipalID, StandingAgentID: command.Target.StandingAgentID,
		ConfigRevision: seam.ConfigRevisionInt(int64(command.ExpectedConfigRevision)), Origin: *send.Origin}
	conversation.RecordToolStarted(actor.OperationID, actor.ToolCallID)
	return actor, selected, command.Target
}

// RegisteredRouteDefaultFixture exposes the durable stores and accepted caller
// to the external test, where importing the tool adapter does not form a cycle.
func RegisteredRouteDefaultFixture(t *testing.T) (*Store, *conversation.Store, *config.Authority, seam.SurfaceEndpoint, seam.LiveControlActor, *seam.RouteModelCoordinate) {
	t.Helper()
	f := newRetryFixture(t)
	actor, parent, _ := f.acceptAgentSubmissionCaller()
	f.s.pools = onePool{pool: routing.Pool{ID: "saved-pool"}}
	return f.s, f.s.conversations, f.auth, f.endpoint, actor, parent
}

func TestCreateDAGDerivesParentRouteFromAcceptedWorkerCaller(t *testing.T) {
	f := newRetryFixture(t)
	actor, selected, target := f.acceptAgentSubmissionCaller()
	cmd := seam.DAGCreateCommand{AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: f.endpoint, ConversationID: target.ConversationID},
		CommandID: seam.NewOpaqueID(), ExpectedConfigRevision: f.auth.Current().Revision,
		ExpectedHeadID: target.HeadID, ExpectedGeneration: target.Generation,
		ParentBindingID: "stale-parent-binding", Agent: &seam.DAGAgentSubmission{Actor: actor},
		Definition: seam.DAGDefinition{Title: "derived parent route", Tasks: []seam.DAGTaskSpec{{
			Key: "task", Title: "task", StandingAgentID: seam.StandingAgentID, Instructions: "record the selected parent route",
			RouteModel: seam.CloneRouteModelCoordinate(selected),
		}}}}
	created, err := f.s.CreateDAG(f.ctx, cmd)
	if err != nil {
		t.Fatalf("DAG create rejected a stale parent binding instead of using accepted caller: %v", err)
	}
	var run *runDoc
	if err := f.s.read(created.RunID, func(r *runDoc) error { var err error; run, err = cloneRun(r); return err }); err != nil {
		t.Fatalf("read created run parent selection: %v", err)
	}
	if run.ParentBinding.RouteModel == nil || !seam.SameRouteModelSelection(run.ParentBinding.RouteModel.RouteModelIntent, selected.RouteModelIntent) {
		t.Fatalf("created run did not derive parent route from accepted caller: %+v", run.ParentBinding.RouteModel)
	}
	if text := f.logs.String(); !strings.Contains(text, "cause=accepted_caller_selection_is_authoritative") ||
		!strings.Contains(text, "DAG parent selection derived from accepted caller") {
		t.Fatalf("derived selection lacks its cause receipt: %s", text)
	}
}
