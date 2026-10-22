package conversation

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestWindowStateCommandReplayCannotOverwriteNewerTabs(t *testing.T) {
	ctx := context.Background()
	l, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "window-state.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, _, err = l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	s := NewStore(l, nil)
	route, err := s.EnsureStandingRoute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := s.OpenEndpoint(ctx, "window-state-host")
	if err != nil {
		t.Fatal(err)
	}
	state, err := s.BindPrimaryConversationWindow(ctx, endpoint)
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.ResumeConversation(ctx, seam.ResumeConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: "window-a", Endpoint: endpoint}, ConversationID: route.Target.ConversationID})
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.NewConversation(ctx, seam.NewConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: "window-b", Endpoint: endpoint}, StandingRouteID: route.RouteID, ExpectedRouteRevision: route.Revision, Title: "Second"})
	if err != nil {
		t.Fatal(err)
	}
	tab := func(m seam.ConversationMutation) seam.WindowConversationTab {
		return seam.WindowConversationTab{ConversationID: m.Conversation.ConversationID,
			AttachmentID: m.Attachment.AttachmentID, AttachmentRevision: m.Attachment.Revision}
	}
	a := seam.WindowConversationStateCommand{CommandID: "saved-a", ExpectedRevision: state.Revision,
		Tabs: []seam.WindowConversationTab{tab(first), tab(second)}, ActiveConversationID: &second.Conversation.ConversationID}
	receiptA, err := s.SetWindowConversationState(ctx, endpoint, a)
	if err != nil {
		t.Fatal(err)
	}
	b := seam.WindowConversationStateCommand{CommandID: "saved-b", ExpectedRevision: receiptA.State.Revision,
		Tabs: []seam.WindowConversationTab{tab(second), tab(first)}, ActiveConversationID: &first.Conversation.ConversationID}
	if _, err = s.SetWindowConversationState(ctx, endpoint, b); err != nil {
		t.Fatal(err)
	}
	replayedA, err := s.SetWindowConversationState(ctx, endpoint, a)
	if err != nil {
		t.Fatalf("exact retry failed: %v", err)
	}
	if replayedA.ReceiptID != receiptA.ReceiptID || !reflect.DeepEqual(replayedA.State, receiptA.State) {
		t.Fatal("exact retry did not return the original immutable receipt")
	}
	current, err := s.ReadWindowConversationState(ctx, endpoint)
	if err != nil {
		t.Fatal(err)
	}
	if current.Revision != receiptA.State.Revision+1 || current.Tabs[0].ConversationID != second.Conversation.ConversationID || current.ActiveConversationID == nil || *current.ActiveConversationID != first.Conversation.ConversationID {
		t.Fatal("replayed older command overwrote the newer tab state")
	}
	a.ActiveConversationID = &first.Conversation.ConversationID
	if _, err = s.SetWindowConversationState(ctx, endpoint, a); err == nil {
		t.Fatal("changed payload reused a command identity")
	} else {
		assertCatalogCode(t, err, seam.CodeConversationActionConflict)
	}
}
