package seam

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestHostGoalControlOutsideSourceBeforeRealToolTail(t *testing.T) {
	events := []GoalControlEvent{{Kind: GoalControlResumed, GoalID: "goal", GoalRevision: 3,
		CommandReceipt: &GoalControlCommandReceipt{Action: GoalResume, Actor: GoalActorOperator}}}
	content := Content{Blocks: []ContentBlock{
		{Type: ContentBlockText, Text: "source begin", HostInboxBoundary: 1},
		{Type: ContentBlockToolResult},
		{Type: ContentBlockText, Text: "source end", HostInboxBoundary: -1},
		{Type: ContentBlockToolUse},
		{Type: ContentBlockToolResult},
	}}
	req := DispatchRequest{Command: SendCommand{Envelope: Envelope{OperationID: "current"}, Input: content},
		HostGoalControlEvents: events, Keyframe: "host keyframe"}
	got := req.CurrentPromptInput()
	if len(got.Blocks) != 7 || !got.Blocks[3].HostGoalControlMetadata ||
		got.Blocks[3].Text != HostGoalControlPrompt("current", events, false) ||
		got.Blocks[4].Text != "\n\nhost keyframe" || got.Blocks[5].Type != ContentBlockToolUse {
		t.Fatalf("host control was not separate from source and real tail: %#v", got.Blocks)
	}
	if len(content.Blocks) != 5 || content.Blocks[3].Type != ContentBlockToolUse {
		t.Fatal("projection changed canonical accepted input")
	}
	for range 2 {
		got = WithHostGoalControl(got, "current", events, false)
	}
	count := 0
	for _, block := range got.Blocks {
		if block.HostGoalControlMetadata {
			count++
		}
	}
	if count != 1 {
		t.Fatal("repeated projection duplicated lifecycle metadata")
	}
}

func TestHostGoalControlWorkingRedispatchAndTransientFields(t *testing.T) {
	events := []GoalControlEvent{{Kind: GoalControlAutomaticContinuation, GoalID: "g", BoundaryOperationID: "prior"}}
	req := DispatchRequest{Command: SendCommand{Envelope: Envelope{OperationID: "op"}},
		HostGoalControlEvents: events,
		WorkingTurns: &WorkingTurnSequence{Turns: []WorkingTurn{
			{Role: WorkingTurnUser, Content: TextContent("original goal-origin payload")},
			{Role: WorkingTurnAssistant, Content: TextContent("tool request")},
			{Role: WorkingTurnUser, Content: TextContent("tool result")},
		}}}
	for range 2 {
		projected := req.CurrentPromptWorkingTurns()
		if len(projected.Turns[0].Content.Blocks) != 2 ||
			!projected.Turns[0].Content.Blocks[1].HostGoalControlMetadata ||
			len(projected.Turns[2].Content.Blocks) != 1 {
			t.Fatal("tool redispatch dropped or misplaced the current operation control")
		}
	}
	if len(req.WorkingTurns.Turns[0].Content.Blocks) != 1 {
		t.Fatal("projection changed saved working turn")
	}
	raw, err := json.Marshal(req)
	if err != nil || strings.Contains(string(raw), "automatic_continuation") {
		t.Fatal("host control fields entered a serialized dispatch request")
	}
	var block ContentBlock
	if err := json.Unmarshal([]byte(`{"type":"text","HostInboxBoundary":1,"HostGoalControlMetadata":true}`), &block); err != nil || block.HostInboxBoundary != 0 || block.HostGoalControlMetadata {
		t.Fatal("page JSON supplied transient host placement authority")
	}
}
