package conversation

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// An unreadable rollover record leaves that conversation without a bootstrap
// and is not an error; a recorded successor's bootstrap is served.
func TestRolloverBootstrapReadsRecordedLinks(t *testing.T) {
	ctx := context.Background()
	s, parent, unrelated := rehomeFixture(t)
	succ := seam.ConversationCoordinate{ConversationID: "bootstrap-successor", StandingAgentID: parent.StandingAgentID, HeadID: "bootstrap-head", Generation: 1}
	fact := rolloverFact{View: seam.ContextRollover{CommandID: "bootstrap-link", Phase: "committed", Predecessor: parent, Successor: &succ,
		Bootstrap: "served handoff", UpdatedAt: time.Now().UTC()}, Title: "continued", TitleSource: "manual"}
	if err := s.transcriptFiles.AppendFact(ctx, string(succ.ConversationID), factRollover, fact); err != nil {
		t.Fatal(err)
	}
	unreadableRolloverRecord(t, s.transcriptFiles, string(unrelated.ConversationID))
	if err := s.rebuildCommittedRollovers(ctx, s.transcriptFiles); err != nil {
		t.Fatal(err)
	}
	if boot, err := s.ReadContextBootstrap(ctx, unrelated.ConversationID); err != nil || boot != "" {
		t.Fatalf("unread record: bootstrap=%q err=%v", boot, err)
	}
	if boot, err := s.ReadContextBootstrap(ctx, succ.ConversationID); err != nil || boot != "served handoff" {
		t.Fatalf("recorded successor: bootstrap=%q err=%v", boot, err)
	}
}
