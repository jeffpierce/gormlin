package conversation

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestLocalInboxExactRetryWitness(t *testing.T) {
	ctx := context.Background()
	s, from, _ := rehomeFixture(t)
	cmd := seam.InboxSubmit{AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: from.ConversationID}, ItemID: seam.NewOpaqueID(), Content: seam.TextContent("original"), Mode: "interrupt", InterruptOperationID: seam.NewOpaqueID()}
	cmd.RouteModel = &seam.RouteModelIntent{AccountID: "account-a", BillingLaneID: "payer-a", VendorModelID: "model-a"}
	cmd.FallbackBinding = &seam.BindingCoordinate{AccountID: "fallback-a", ModelBindingID: "binding-a"}
	first, err := s.SubmitInbox(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	replay := cmd
	replay.InterruptOperationID = seam.NewOpaqueID()
	again, err := s.SubmitInbox(ctx, replay)
	if err != nil || again.InterruptOperationID != first.InterruptOperationID || again.Send.MessageID != first.Send.MessageID {
		t.Fatalf("replay %+v %v", again, err)
	}
	wrong := cmd
	wrong.Content = seam.TextContent("different")
	if _, err = s.SubmitInbox(ctx, wrong); err == nil {
		t.Fatal("different payload reused item ID")
	}
	wrong = cmd
	changedRoute := *cmd.RouteModel
	changedRoute.BillingLaneID = "payer-b"
	wrong.RouteModel = &changedRoute
	if _, err = s.SubmitInbox(ctx, wrong); err == nil {
		t.Fatal("different route payer reused item ID")
	}
	wrong = cmd
	changedFallback := *cmd.FallbackBinding
	changedFallback.AccountID = "fallback-b"
	wrong.FallbackBinding = &changedFallback
	if _, err = s.SubmitInbox(ctx, wrong); err == nil {
		t.Fatal("different fallback account reused item ID")
	}
	files := s.transcriptFiles
	unlockConv1 := files.lockConv(string(from.ConversationID), "test")
	state, _, _, err := files.state(string(from.ConversationID))
	if err != nil {
		unlockConv1()
		t.Fatal(err)
	}
	var entry string
	count := 0
	for _, line := range state.ordered {
		if line.Kind == factKinds && line.Fact == factInboxQueue {
			entry = line.EntryID
			count++
		}
	}
	unlockConv1()
	if count != 1 {
		t.Fatalf("queue facts before reconciliation: %d", count)
	}
	f := s.flight()
	f.mu.Lock()
	delete(f.inbox, cmd.ItemID)
	identity, err := inboxRequestIdentity(cmd)
	if err != nil {
		f.mu.Unlock()
		t.Fatal(err)
	}
	f.inboxSubmissions[cmd.ItemID] = &inboxSubmissionAttempt{item: first, principal: cmd.Endpoint.PrincipalID, mode: cmd.Mode, requestIdentity: identity, cause: &TranscriptAppendError{ConversationID: string(from.ConversationID), EntryID: entry, MayHaveWritten: true, Err: errors.New("synthetic uncertain acknowledgement")}}
	f.mu.Unlock()
	again, err = s.SubmitInbox(ctx, replay)
	if err != nil || again.Send.MessageID != first.Send.MessageID || again.InterruptOperationID != first.InterruptOperationID {
		t.Fatalf("reconcile %+v %v", again, err)
	}
	unlockConv2 := files.lockConv(string(from.ConversationID), "test")
	state, _, _, err = files.state(string(from.ConversationID))
	if err != nil {
		unlockConv2()
		t.Fatal(err)
	}
	count = 0
	for _, line := range state.ordered {
		if line.Kind == factKinds && line.Fact == factInboxQueue {
			count++
		}
	}
	unlockConv2()
	if count != 1 {
		t.Fatalf("queue facts after reconciliation: %d", count)
	}
	edited, err := s.EditInbox(ctx, seam.InboxMutation{AttachmentCoordinate: cmd.AttachmentCoordinate, ItemID: cmd.ItemID, ExpectedRevision: first.Revision, Content: seam.TextContent("edited")}, false)
	if err != nil {
		t.Fatal(err)
	}
	again, err = s.SubmitInbox(ctx, replay)
	if err != nil || again.Revision != edited.Revision || again.Content.Blocks[0].Text != "edited" {
		t.Fatalf("retry must retain operator edit: %+v %v", again, err)
	}
}
