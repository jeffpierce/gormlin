package dag

import (
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCreateParentDerivesRouteFromAcceptedWorkerCaller(t *testing.T) {
	f := newRetryFixture(t)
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
	accepted := seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: "accepted-parent",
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
	actor := seam.LiveControlActor{OperationID: "accepted-parent", ToolCallID: "child-submit",
		StandingAgentID: command.Target.StandingAgentID,
		ConfigRevision:  seam.ConfigRevisionInt(int64(command.ExpectedConfigRevision)), Origin: *send.Origin}
	conversation.RecordToolStarted(actor.OperationID, actor.ToolCallID)
	claimed := seam.CloneRouteModelCoordinate(selected)
	claimed.RouteInstanceID = "different-route"
	cmd := seam.DAGCreateCommand{AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: command.Target.ConversationID},
		CommandID:      seam.NewOpaqueID(),
		ExpectedHeadID: command.Target.HeadID, ExpectedGeneration: command.Target.Generation,
		ParentRouteModel: claimed, Agent: &seam.DAGAgentSubmission{Actor: actor}}
	if _, _, err := f.s.createParent(f.ctx, &cmd); err != nil {
		t.Fatalf("parent route rejected a selection drift instead of using accepted caller: %v", err)
	}
	if cmd.ParentRouteModel == nil || !seam.SameRouteModelSelection(cmd.ParentRouteModel.RouteModelIntent, selected.RouteModelIntent) || cmd.ParentBindingID != "" {
		t.Fatalf("parent route selection was not derived from accepted caller: %+v", cmd.ParentRouteModel)
	}
	if text := f.logs.String(); !strings.Contains(text, "cause=accepted_caller_selection_is_authoritative") ||
		!strings.Contains(text, "DAG parent selection derived from accepted caller") {
		t.Fatalf("derived selection lacks its cause receipt: %s", text)
	}
}
