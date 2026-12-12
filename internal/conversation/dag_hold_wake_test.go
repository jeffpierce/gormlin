package conversation

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestDAGHoldWakeUsesMainAndSharedReplay(t *testing.T) {
	ctx := context.Background()
	s, main, other := rehomeFixture(t)
	if _, _, err := hub.setRoute(ctx, string(main.StandingAgentID), main.ConversationID); err != nil {
		t.Fatal(err)
	}
	hold := seam.InboxDAGHold{RunID: "run", TaskID: "task", HoldID: "hold", Generation: 1, OwnerID: main.StandingAgentID}
	text := "Hold on run Example (run) task build/task: Which branch should I use?"
	s.AdmitDAGHoldWake(ctx, ctx, "test", other, 1, hold, seam.TextContent(text))

	rows, err := s.transcriptFiles.FactHistory(ctx, string(main.ConversationID), factInboxQueue)
	if err != nil || len(rows) != 1 {
		t.Fatalf("want one queue fact in Main, got %s, %v", rows, err)
	}
	var queue inboxQueueLine
	if err := json.Unmarshal(rows[0], &queue); err != nil || queue.Replay == nil ||
		queue.Replay.Kind != dagHoldWakeProducer || queue.Replay.SourceOwned {
		t.Fatalf("want shared replay queue fact, got %s, %v", rows[0], err)
	}

	restartInboxForReplayTest(t, s)
	if items, _, err := s.qualifyPendingInbox(ctx, main.ConversationID, false, true, seam.InboxScopeAll); err != nil || len(items) != 0 {
		t.Fatalf("hold leaked into the active turn: %+v, %v", items, err)
	}
	item := requireSingleReplayItem(t, s, main.ConversationID, queue.ItemID)
	blocks := seam.InboxContent([]seam.InboxItem{item}).Blocks
	if item.Origin != seam.InboxOriginDAGHold || item.DAGHold == nil || *item.DAGHold != hold ||
		len(blocks) != 2 || !strings.Contains(blocks[0].Text, "DAG hold notice") || blocks[1].Text != text {
		t.Fatalf("unexpected replayed hold: %+v, model blocks %+v", item, blocks)
	}
	if items, err := s.PrepareInboxStart(ctx, other.ConversationID); err != nil || len(items) != 0 {
		t.Fatalf("submitting chat received a hold: %+v, %v", items, err)
	}
}
