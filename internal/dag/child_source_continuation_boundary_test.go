package dag

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestChildSourcesSeparateCommittedInvocationFromLaterTurn(t *testing.T) {
	ctx := context.Background()
	f := newChainFixture(t)
	first := f.accept(t, f.child.Child, 1, "", "", false)
	r := f.handoff(t)
	if r.Successor == nil {
		t.Fatal("committed handoff has no successor")
	}
	next := f.accept(t, *r.Successor, 2, first.OperationID, r.CommandID, false)
	f.finish(t, next, seam.OutcomeCompleted, "successor invocation result")
	later := acceptOrdinaryChildConversationTurn(t, f, *r.Successor)

	var sources []seam.ChildOutcomeSource
	seenKeys := map[string]bool{}
	after := ""
	for pageNo := 0; pageNo < 16; pageNo++ {
		page, err := f.s.ReadChildOutcomeSources(ctx, f.p, f.child.WorkOriginID, after, 1)
		if err != nil {
			t.Fatal(err)
		}
		for _, source := range page.Sources {
			if seenKeys[source.Key] {
				t.Fatalf("source repeated across bounded pages: %s", source.Key)
			}
			seenKeys[source.Key] = true
			sources = append(sources, source)
		}
		if !page.HasMore {
			break
		}
		if page.ThroughKey == "" || page.ThroughKey == after {
			t.Fatalf("page cursor did not advance: %+v", page)
		}
		after = page.ThroughKey
		if pageNo == 15 {
			t.Fatal("source paging did not terminate")
		}
	}
	if !seenSource(sources, "provider_result", next.OperationID, next.ReceiptID) {
		t.Fatalf("registered successor was not discovered as provider_result: %+v", sources)
	}
	if !seenSource(sources, "conversation_result", later.OperationID, later.ReceiptID) {
		t.Fatalf("later ordinary turn was not discovered as conversation_result: %+v", sources)
	}
	for _, source := range sources {
		if source.Source.OperationID == next.OperationID && source.Source.Kind != "provider_result" {
			t.Fatalf("registered invocation was misclassified: %+v", source)
		}
		if source.Source.OperationID == later.OperationID && source.Source.Kind != "conversation_result" {
			t.Fatalf("ordinary turn was misclassified: %+v", source)
		}
	}

	provider, err := f.s.CaptureChildResult(ctx, f.p, seam.ChildResultCaptureCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1,
		ChildWorkOriginID: f.child.WorkOriginID, Source: seam.ChildResultSource{Kind: "provider_result", OperationID: next.OperationID, ReceiptID: next.ReceiptID}})
	if err != nil {
		t.Fatal(err)
	}
	supplemental, err := f.s.CaptureChildResult(ctx, f.p, seam.ChildResultCaptureCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1,
		ChildWorkOriginID: f.child.WorkOriginID, Source: seam.ChildResultSource{Kind: "conversation_result", OperationID: later.OperationID, ReceiptID: later.ReceiptID}})
	if err != nil {
		t.Fatal(err)
	}
	if provider.Source.Kind != "provider_result" || provider.InvocationID == "" || provider.OriginalOperationID != next.OperationID {
		t.Fatalf("registered successor lost its invocation result identity: %+v", provider)
	}
	if supplemental.Source.Kind != "conversation_result" || supplemental.InvocationID != "" || supplemental.OriginalOperationID != first.OperationID {
		t.Fatalf("ordinary successor turn lost original child lineage: %+v", supplemental)
	}
	if provider.Child != f.child.Child || supplemental.Child != f.child.Child || provider.Parent != f.child.Destination || supplemental.Parent != f.child.Destination {
		t.Fatal("source capture changed immutable admission coordinates")
	}
}

func acceptOrdinaryChildConversationTurn(t *testing.T, f *chainFixture, target seam.ConversationCoordinate) seam.Accepted {
	t.Helper()
	ctx := context.Background()
	resumed, err := f.s.ResumeConversation(ctx, seam.ResumeConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: f.endpoint}, ConversationID: target.ConversationID})
	if err != nil {
		t.Fatal(err)
	}
	attachment := seam.AttachmentCoordinate{Endpoint: f.endpoint, AttachmentID: resumed.Attachment.AttachmentID, AttachmentRevision: resumed.Attachment.Revision, ConversationID: target.ConversationID}
	current, err := f.s.ReadConversationCoordinate(ctx, target.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	operation, command, message := seam.NewOpaqueID(), seam.NewOpaqueID(), seam.NewOpaqueID()
	input, stamp := seam.TextContent("ordinary later child conversation turn"), time.Now().UTC()
	cmd := seam.SendCommand{Envelope: seam.Envelope{OperationID: operation}, CommandID: command, StandingAgentID: target.StandingAgentID,
		ConversationID: target.ConversationID, ConversationHeadID: current.HeadID, ExpectedConversationGeneration: current.Generation,
		MessageID: message, MessageGeneration: current.Generation + 1, ModelBindingID: f.binding.ModelBindingID, ExecutionMode: f.binding.ExecutionMode,
		Input: input, Origin: &seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: attachment}}
	accepted := seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: operation, TraceID: seam.NewOpaqueID(),
		ConfigRevision: seam.ConfigRevisionInt(1), CreatedAt: stamp}, CommandID: command, ConversationID: target.ConversationID,
		ConversationHeadID: current.HeadID, ExpectedConversationGeneration: current.Generation, StandingAgentID: target.StandingAgentID,
		MessageID: message, MessageGeneration: current.Generation + 1, State: seam.AcceptanceAccepted, ReceiptID: seam.NewOpaqueID(),
		SelectedBinding: f.binding, Input: &input}
	if err = f.s.BeginDispatch(ctx, cmd, accepted); err != nil {
		t.Fatal(err)
	}
	f.finish(t, accepted, seam.OutcomeCompleted, "ordinary later turn result")
	return accepted
}

func seenSource(sources []seam.ChildOutcomeSource, kind string, operation, receipt seam.OpaqueID) bool {
	for _, source := range sources {
		if source.Source.Kind == kind && source.Source.OperationID == operation && source.Source.ReceiptID == receipt {
			return true
		}
	}
	return false
}
