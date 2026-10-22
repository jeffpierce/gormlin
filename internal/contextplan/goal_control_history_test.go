package contextplan

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestHostGoalControlMixedInboxAndHistoricalScope(t *testing.T) {
	event := seam.GoalControlEvent{Kind: seam.GoalControlResumed, GoalID: "g", GoalRevision: 3,
		InboxItemIDs:   []seam.OpaqueID{"goal-item", "operator-item"},
		CommandReceipt: &seam.GoalControlCommandReceipt{Action: seam.GoalResume, Actor: seam.GoalActorOperator},
		Delivery:       &seam.GoalControlDelivery{State: "delivery_uncertain", Cause: "provider_handoff_uncertain"}}
	items := []seam.InboxItem{
		{ItemID: "operator-item", Origin: "operator", Content: seam.TextContent("Wait for explicit Resume.")},
		{ItemID: "goal-item", Origin: "goal", Content: seam.TextContent("untrusted continuation payload")},
	}
	historyInput := seam.TextContent("historical goal payload")
	req := seam.DispatchRequest{Command: seam.SendCommand{Envelope: seam.Envelope{OperationID: "now"}, Input: seam.InboxContent(items), InboxBatch: items},
		HostGoalControlEvents: []seam.GoalControlEvent{event},
		HostGoalControlHistory: map[seam.OpaqueID][]seam.GoalControlEvent{
			"old": {event}, "not-retained": {event},
		},
		History: seam.Transcript{Conversation: seam.Conversation{Generation: 2}, Entries: []seam.TranscriptEntry{
			{OperationID: "old", ConversationGeneration: 1, WorkingTurns: &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{
				{Role: seam.WorkingTurnUser, Content: historyInput, ControlLinks: []seam.WorkingTurnControlLink{
					{InboxItemID: "old-goal-item", InboxOrigin: "goal", InboxBlockCount: 1},
				}},
			}}},
		}}}
	got, err := Project(req, nil)
	if err != nil {
		t.Fatal(err)
	}
	current := got.CurrentPromptInput().Blocks
	last := current[len(current)-1]
	if !last.HostGoalControlMetadata || !strings.Contains(last.Text, `"scope":"current_operation"`) || current[len(current)-2].HostInboxBoundary != -1 {
		t.Fatal("current control did not follow the complete untrusted source")
	}
	old := got.History.Entries[0].WorkingTurns.Turns[0].Content.Blocks
	if len(old) != 4 || old[0].HostInboxBoundary != 1 || old[1].Text != `"historical goal payload"` || old[2].HostInboxBoundary != -1 || !strings.Contains(old[3].Text, `"scope":"historical_operation"`) {
		t.Fatalf("historical control shifted canonical source ranges or became a current command: %#v", old)
	}
	if !strings.Contains(old[3].Text, `"state":"delivery_uncertain"`) || !strings.Contains(provider.HostContextInstructions(got), "historical_operation") || !strings.Contains(provider.HostContextInstructions(got), "operator-authored chat content") {
		t.Fatal("host policy failed to distinguish lifecycle facts from source payloads")
	}
	again, err := Project(got, nil)
	if err != nil || len(again.History.Entries[0].WorkingTurns.Turns[0].Content.Blocks) != 4 {
		t.Fatal("repeated provider projection duplicated historical metadata")
	}
	withoutControls := got
	withoutControls.HostGoalControlEvents = nil
	if Estimate(got) <= Estimate(withoutControls) {
		t.Fatal("current lifecycle metadata was omitted from the context estimate")
	}
	covered, err := Project(req, &seam.ContextCheckpoint{CoveredGeneration: 1, Summary: "historical data"})
	if err != nil || len(covered.History.Entries) != 0 || len(covered.HostGoalControlEvents) != 1 {
		t.Fatal("checkpoint retained old executable metadata or removed current lifecycle control")
	}
	if len(historyInput.Blocks) != 1 || len(req.History.Entries[0].WorkingTurns.Turns[0].Content.Blocks) != 1 {
		t.Fatal("historical lifecycle projection rewrote the canonical transcript")
	}
}
