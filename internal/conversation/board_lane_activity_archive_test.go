package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A finished run whose parent chat the operator archived still opens on the Board
// (live 0.1.540: the newest run's parent was archived and every Board run read failed
// with "The exact conversation has no saved head."). A conversation in neither the
// live catalog nor the archive is still refused.
func TestBoardLaneActivityReadsArchivedConversation(t *testing.T) {
	ctx := context.Background()
	s, from, _ := rehomeFixture(t)
	if _, err := s.ArchiveConversation(ctx, seam.ConversationArchiveCommand{ConversationID: from.ConversationID, By: "operator"}); err != nil {
		t.Fatal(err)
	}
	if _, err := readCoordinate(ctx, from.ConversationID); err == nil {
		t.Fatal("conversation is still live after archive; the test is not exercising the archive")
	}
	activity, err := s.ReadBoardLaneActivity(ctx, []seam.ConversationCoordinate{from})
	if err != nil {
		t.Fatalf("Board lane activity refused an archived conversation: %v", err)
	}
	if activity.ActivityToken == "" || activity.Reason != "settled" {
		t.Fatalf("archived conversation activity = %+v", activity)
	}
	missing := seam.ConversationCoordinate{ConversationID: seam.NewOpaqueID(), StandingAgentID: from.StandingAgentID}
	if _, err = s.ReadBoardLaneActivity(ctx, []seam.ConversationCoordinate{missing}); err == nil {
		t.Fatal("Board lane activity accepted a conversation that exists nowhere")
	}
}
