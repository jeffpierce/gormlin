package codex

import (
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestNewThreadSeedLeavesOutMarkedGoalBlocks(t *testing.T) {
	input := seam.TextContent("old question")
	response := seam.TextContent("old answer")
	appends := []seam.HostPromptAppend{{Text: "earlier goal block", GoalPrompt: true}, {Text: "other host context"}}
	for name, entry := range map[string]seam.TranscriptEntry{
		"rows": {Input: input, Response: &response, HostPromptAppends: appends},
		"working turns": {HostPromptAppends: appends, WorkingTurns: &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{
			{Role: seam.WorkingTurnUser, Content: input}, {Sequence: 1, Role: seam.WorkingTurnAssistant, Content: response}}}},
	} {
		t.Run(name, func(t *testing.T) {
			req := seam.DispatchRequest{NativeThreadSeedPrepared: true, Command: seam.SendCommand{Input: seam.TextContent("new question")},
				History: seam.Transcript{Entries: []seam.TranscriptEntry{entry}}}
			inputs, report, err := buildBoundedContextInputs(context.Background(), req, codexFrameBytes)
			if err != nil || len(inputs) != 1 {
				t.Fatalf("inputs = %d, %v", len(inputs), err)
			}
			if strings.Contains(inputs[0].Text, "earlier goal block") {
				t.Error("the new thread carries an earlier turn's goal block")
			}
			for _, want := range []string{"old question", "old answer", "other host context", "new question"} {
				if strings.Count(inputs[0].Text, want) != 1 {
					t.Errorf("the new thread carries %q %d times, want once", want, strings.Count(inputs[0].Text, want))
				}
			}
			if report.HistoryGoalBlocksOmitted != 1 || report.HistoryEntriesSent != 1 || len(entry.HostPromptAppends) != 2 {
				t.Errorf("report = %+v, saved appends = %d", report, len(entry.HostPromptAppends))
			}
		})
	}
}
