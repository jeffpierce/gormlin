package seam

import (
	"strings"
	"testing"
)

func TestKeyframeProjectsIntoCurrentPromptWithoutChangingAcceptedInput(t *testing.T) {
	req := DispatchRequest{
		Command: SendCommand{Input: Content{Blocks: []ContentBlock{
			{Type: ContentBlockText, Text: "question"},
			{Type: ContentBlockToolUse},
			{Type: ContentBlockToolResult},
		}}},
		Keyframe: "[Gormlin harness keyframe] now",
	}
	projected := req.CurrentPromptInput()
	if len(projected.Blocks) != 4 || projected.Blocks[1].Type != ContentBlockText ||
		!projected.Blocks[1].HostPromptMetadata ||
		projected.Blocks[1].Text != "\n\n[Gormlin harness keyframe] now" ||
		projected.Blocks[2].Type != ContentBlockToolUse {
		t.Fatalf("keyframe moved outside current user prompt: %#v", projected.Blocks)
	}
	if len(req.Command.Input.Blocks) != 3 {
		t.Fatal("provider projection changed the accepted user input")
	}
}

func TestKeyframeWorkingProjectionDoesNotChangeJournal(t *testing.T) {
	journal := &WorkingTurnSequence{Turns: []WorkingTurn{
		{Role: WorkingTurnUser, Content: TextContent("question")},
		{Role: WorkingTurnAssistant, Content: TextContent("answer")},
	}}
	req := DispatchRequest{WorkingTurns: journal, Keyframe: "[Gormlin harness keyframe] now"}
	for i := 0; i < 2; i++ {
		projected := req.CurrentPromptWorkingTurns()
		if len(projected.Turns[0].Content.Blocks) != 2 ||
			!projected.Turns[0].Content.Blocks[1].HostPromptMetadata ||
			projected.Turns[0].Content.Blocks[1].Text != "\n\n[Gormlin harness keyframe] now" ||
			len(projected.Turns[1].Content.Blocks) != 1 {
			t.Fatalf("redispatch projection changed: %#v", projected.Turns)
		}
	}
	if len(journal.Turns[0].Content.Blocks) != 1 {
		t.Fatal("provider projection changed the durable working turns")
	}
}

func TestSummaryProjectsOnceAsDataOnPlainAndWorkingRedispatch(t *testing.T) {
	req := DispatchRequest{ContextSummary: "summary-marker", Command: SendCommand{Input: TextContent("accepted question")},
		WorkingTurns: &WorkingTurnSequence{Turns: []WorkingTurn{{Role: WorkingTurnUser, Content: TextContent("accepted question")},
			{Role: WorkingTurnAssistant, Content: TextContent("tail")}}}}
	for range 2 {
		plain, working := req.CurrentPromptInput(), req.CurrentPromptWorkingTurns()
		for _, content := range []Content{plain, working.Turns[0].Content} {
			if len(content.Blocks) != 2 || !strings.Contains(content.Blocks[0].Text, "summary-marker") ||
				content.Blocks[0].HostPromptMetadata || content.Blocks[1].Text != "accepted question" {
				t.Fatalf("summary was not projected once as historical data: %+v", content)
			}
		}
	}
	if len(req.Command.Input.Blocks) != 1 || len(req.WorkingTurns.Turns[0].Content.Blocks) != 1 ||
		req.WorkingTurns.Turns[1].Content.Blocks[0].Text != "tail" {
		t.Fatal("summary projection rewrote canonical input or transcript")
	}
}

func TestRetainedSentFramesProjectAcrossUserTurnsWithoutChangingHistory(t *testing.T) {
	firstFrame := "[Gormlin harness keyframe] frozen at first send"
	currentFrame := "[Gormlin harness keyframe] current turn"
	prior := TranscriptEntry{Input: TextContent("first accepted input"), Response: ptrContent(TextContent("first answer")),
		SentKeyframe: &firstFrame, WorkingTurns: &WorkingTurnSequence{Turns: []WorkingTurn{
			{Sequence: 0, Role: WorkingTurnUser, Content: TextContent("first accepted input")},
			{Sequence: 1, Role: WorkingTurnAssistant, Content: TextContent("first answer")},
		}}}
	history := Transcript{Entries: []TranscriptEntry{prior}}
	request := DispatchRequest{History: history, Keyframe: currentFrame,
		Command: SendCommand{Input: TextContent("second accepted input")},
		WorkingTurns: &WorkingTurnSequence{Turns: []WorkingTurn{{Sequence: 0, Role: WorkingTurnUser,
			Content: TextContent("second accepted input")}}}}
	projectedHistory := request.History.WithRetainedSentKeyframes()
	projectedCurrent := request.CurrentPromptWorkingTurns()
	if projectedHistory.Entries[0].WorkingTurns.Turns[0].Content.Blocks[1].Text != "\n\n"+firstFrame ||
		!projectedHistory.Entries[0].WorkingTurns.Turns[0].Content.Blocks[1].HostPromptMetadata {
		t.Fatal("prior operation's sent frame was not attached as hidden host metadata")
	}
	if projectedCurrent.Turns[0].Content.Blocks[1].Text != "\n\n"+currentFrame {
		t.Fatal("current operation did not receive its own keyframe")
	}
	if history.Entries[0].WorkingTurns.Turns[0].Content.Blocks[0].Text != "first accepted input" ||
		request.WorkingTurns.Turns[0].Content.Blocks[0].Text != "second accepted input" {
		t.Fatal("detached provider projection changed accepted input or durable history")
	}
	if absent := (Transcript{Entries: []TranscriptEntry{{Input: TextContent("legacy")}}}).WithRetainedSentKeyframes(); absent.Entries[0].Input.Blocks[0].Text != "legacy" || len(absent.Entries[0].Input.Blocks) != 1 {
		t.Fatal("legacy operation without a saved frame received invented metadata")
	}
}

func TestHostPromptAppendsKeepChronologicalOrderAtSameBoundary(t *testing.T) {
	working := &WorkingTurnSequence{Turns: []WorkingTurn{
		{Sequence: 0, Role: WorkingTurnUser, Content: TextContent("accepted input")},
		{Sequence: 1, Role: WorkingTurnAssistant, Content: TextContent("tool request")},
	}}
	request := DispatchRequest{WorkingTurns: working, HostPromptAppends: []HostPromptAppend{
		{AfterSequence: 1, Text: "first host addition"},
		{AfterSequence: 1, Text: "second host addition"},
	}}
	projected := request.CurrentPromptWorkingTurns()
	if len(projected.Turns) != 4 || projected.Turns[2].Content.Blocks[0].Text != "first host addition" ||
		projected.Turns[3].Content.Blocks[0].Text != "second host addition" {
		t.Fatalf("same-boundary host additions changed chronological order: %#v", projected.Turns)
	}
	if len(working.Turns) != 2 || working.Turns[1].Content.Blocks[0].Text != "tool request" {
		t.Fatal("host append projection changed the canonical working turns")
	}
}

func ptrContent(content Content) *Content { return &content }
