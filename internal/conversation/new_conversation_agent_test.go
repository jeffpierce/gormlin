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
	made := newChatKeepingPrimeMain(t, s, from.ConversationID)
	if made.StandingAgentID != assistant {
		t.Errorf("new chat agent = %q, want %q", made.StandingAgentID, assistant)
	}
	if after, err := s.ReadAgentRoute(ctx, assistant); err != nil || after.Target.ConversationID != assistantMain.ConversationID {
		t.Errorf("Assistant's Main = %q, %v; want %q", after.Target.ConversationID, err, assistantMain.ConversationID)
	}
}

func TestNewConversationFromPrimeChatLeavesPrimeMain(t *testing.T) {
	s, _, _ := rehomeFixture(t)
	from, err := createRoot(context.Background(), StandingAgentID, "Prime side chat")
	if err != nil {
		t.Fatal(err)
	}
	if made := newChatKeepingPrimeMain(t, s, from.ConversationID); made.StandingAgentID != StandingAgentID {
		t.Errorf("new chat agent = %q, want %q", made.StandingAgentID, StandingAgentID)
	}
}

func newChatKeepingPrimeMain(t *testing.T, s *Store, from seam.OpaqueID) seam.ConversationCoordinate {
	t.Helper()
	ctx := context.Background()
	before, err := s.EnsureStandingRoute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	made, err := s.NewConversation(ctx, seam.NewConversationCommand{
		CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID()}, FromConversationID: from})
	if err != nil {
		t.Fatal(err)
	}
	after, err := s.EnsureStandingRoute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if after != before || made.StandingRoute != before {
		t.Errorf("Prime's Main = %q, reply says %q; want %q unmoved", after.Target.ConversationID,
			made.StandingRoute.Target.ConversationID, before.Target.ConversationID)
	}
	return made.Conversation
}
