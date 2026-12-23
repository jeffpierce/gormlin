package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Reported 2026-12-23: /new in an Assistant chat opened a Prime chat and made
// it Prime's Main. A new chat keeps the agent of the chat the operator was in,
// and only Make Main moves a Main.
func TestNewConversationFromAssistantChatStaysWithAssistantAndMovesNoMain(t *testing.T) {
	ctx := context.Background()
	s, _, _ := rehomeFixture(t)
	const assistant = "agent:assistant:main"
	assistantMain, err := createRootWithTitleSource(ctx, assistant, "Main", "manual")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = hub.setRoute(ctx, assistant, assistantMain.ConversationID); err != nil {
		t.Fatal(err)
	}
	from, err := createRootWithTitleSource(ctx, assistant, "Side chat", "manual")
	if err != nil {
		t.Fatal(err)
	}
	prime, err := s.EnsureStandingRoute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	made, err := s.NewConversation(ctx, seam.NewConversationCommand{
		CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID()}, FromConversationID: from.ConversationID})
	if err != nil {
		t.Fatal(err)
	}
	if made.Conversation.StandingAgentID != assistant {
		t.Errorf("new chat agent = %q, want %q", made.Conversation.StandingAgentID, assistant)
	}
	if after, err := s.EnsureStandingRoute(ctx); err != nil || after != prime {
		t.Errorf("Prime's Main = %q, %v; want %q", after.Target.ConversationID, err, prime.Target.ConversationID)
	}
	if after, err := s.ReadAgentRoute(ctx, assistant); err != nil || after.Target.ConversationID != assistantMain.ConversationID {
		t.Errorf("Assistant's Main = %q, %v; want %q", after.Target.ConversationID, err, assistantMain.ConversationID)
	}
}
