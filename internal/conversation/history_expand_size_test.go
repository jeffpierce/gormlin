package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// "Show full output" reads one result back from the saved turn. It must come
// whole at any size, and whatever else the turn holds: a 6 MiB result once came
// back as nothing, because it counted against the limit for the rest.
func TestExpandReturnsTheNamedResultWhole(t *testing.T) {
	for _, tt := range []struct {
		name         string
		size, others int // the named result's bytes, and how many other calls the turn made
	}{
		{"under every limit", 64 << 10, 2},
		{"over the turn's limit", 4 << 20, 2},
		{"over the hard limit", 6 << 20, 2},
		{"over a journal payload", 12 << 20, 2},
		{"small, beside too many calls to list", 64 << 10, 20000},
	} {
		t.Run(tt.name, func(t *testing.T) {
			const id, named = "expand-size", "call-named"
			ctx := context.Background()
			files, err := NewTranscriptFiles(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if err := files.AppendFact(ctx, id, factRoot, ConversationRoot{StandingAgentID: "agent"}); err != nil {
				t.Fatal(err)
			}
			if err := files.AppendFact(ctx, id, factHead, makeHead(id, "root", 0, "", time.Now())); err != nil {
				t.Fatal(err)
			}
			output := strings.Repeat("0123456789abcde\n", tt.size/16)
			var blocks []seam.ContentBlock
			add := func(call, text string) {
				blocks = append(blocks,
					seam.ContentBlock{Type: seam.ContentBlockToolUse, ToolCall: &seam.ToolCall{ID: seam.OpaqueID(call), Name: "fs", Arguments: json.RawMessage(`{"path":"a"}`)}},
					seam.ContentBlock{Type: seam.ContentBlockToolResult, ToolResult: &seam.ToolResult{ToolCallID: seam.OpaqueID(call), Content: seam.TextContent(text)}})
			}
			for i := range tt.others {
				if i == tt.others/2 {
					add(named, output)
				}
				add(fmt.Sprintf("call-%d", i), strings.Repeat("y", 100))
			}
			working := &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{
				{Sequence: 0, Role: seam.WorkingTurnUser, Content: seam.TextContent("hello")},
				{Sequence: 1, Role: seam.WorkingTurnAssistant, Content: seam.Content{Blocks: blocks}}}}
			for _, role := range []string{"user", "assistant"} {
				m := Message{MessageID: "op-" + role, ConversationID: id, Content: json.RawMessage(`{"blocks":[{"type":"text","text":"saved"}]}`), WorkingTurns: working}
				if _, _, err := files.AppendMessage(ctx, m, 1, role, "op"); err != nil {
					t.Fatal(err)
				}
			}
			result, err := json.Marshal(seam.Result{Envelope: seam.Envelope{OperationID: "op"}, ConversationID: id, MessageID: "op-user",
				ConversationHeadID: "op-head", ConversationGeneration: 1, Outcome: seam.OutcomeCompleted, WorkingTurns: working})
			if err != nil {
				t.Fatal(err)
			}
			ref, err := files.AppendResult(ctx, id, "op", 1, result, nil, nil)
			if err != nil {
				t.Fatal(err)
			}

			snapshot, err := files.captureHistoryEntry(ctx, seam.ConversationAttachment{ConversationID: id}, ref.EntryID)
			if err != nil {
				t.Fatal(err)
			}
			snapshot.full, snapshot.whole = true, named
			page, err := (&Store{log: slog.Default()}).historyPage(id, snapshot)
			if err != nil {
				t.Fatal(err)
			}
			calls, got := 0, ""
			for _, item := range page.Items {
				for _, entry := range item.Entries {
					if entry.WorkingTurns == nil {
						continue
					}
					for _, turn := range entry.WorkingTurns.Turns {
						for _, block := range turn.Content.Blocks {
							if block.ToolCall != nil && block.ToolCall.ID == named {
								calls++
							}
							if block.ToolResult != nil && block.ToolResult.ToolCallID == named {
								got += block.ToolResult.Content.Blocks[0].Text
							}
						}
					}
				}
			}
			if calls != 1 || got != output {
				t.Errorf("the named call is listed %d times with %d of its %d bytes", calls, len(got), len(output))
			}
		})
	}
}
