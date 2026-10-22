package conversation

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Controlled crash-stage frames protect the preferred WorkingTurns projection,
// which both provider history and the UI consume instead of flat Response.
// The jsonl runs reload through the canonical transcript lines production uses.
// first_round_no_journal is an ordinary turn stopped before its first boundary.
func TestInterruptedWorkingSettlementKeepsExactTailAndSteering(t *testing.T) {
	var runs []string
	for _, authority := range []string{"ledger", "jsonl"} {
		for _, stage := range []string{"after_checkpoint", "completion_before_checkpoint", "legacy_no_checkpoint", "first_round_no_journal"} {
			runs = append(runs, authority+"/"+stage)
		}
	}
	for _, run := range runs {
		authority, stage, _ := strings.Cut(run, "/")
		t.Run(run, func(t *testing.T) {
			ctx := context.Background()
			f := openPartialHydrationFixture(t)
			if authority == "jsonl" {
				enableFixtureTranscriptFiles(t, f)
			}
			cmd, stamp := f.begin(t, "working-crash", "working-command", "working-message", seam.TextContent("accepted input"))
			f.store.SetCurrentEndpoint(f.attachment.Endpoint)
			f.store.SetDispatchActivityReader(fixedDispatchActivity{active: false})
			tx, err := f.ledger.BeginWrite(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = tx.Exec(ctx, `UPDATE dispatch_intents SET accepted_json=json_set(accepted_json,'$.selected_binding.execution_mode',?) WHERE operation_id=?`,
				string(seam.ExecutionModeOrdinary), cmd.OperationID); err != nil {
				t.Fatal(err)
			}
			if _, err = tx.Exec(ctx, `INSERT INTO provider_attempts(operation_id,conversation_id,accepted_head,decision_json,session_json,state,created_at)
				VALUES(?,?,?,'{}','{}','pending',?)`, cmd.OperationID, cmd.ConversationID, cmd.ConversationHeadID, stamp); err != nil {
				t.Fatal(err)
			}
			if err = tx.Commit(); err != nil {
				t.Fatal(err)
			}
			var frameSequence int64
			appendEvent := func(kind seam.StreamEventType, blocks ...seam.ContentBlock) {
				event := seam.StreamEvent{Envelope: seam.Envelope{SchemaVersion: seam.SchemaStreamEvent, OperationID: cmd.OperationID, CreatedAt: stamp},
					EventType: kind, Sequence: frameSequence, Delta: &seam.Content{Blocks: blocks}}
				if kind == seam.StreamToolStarted {
					event.ToolEvent = &seam.ToolStreamPayload{ToolCallID: blocks[0].ToolCall.ID}
				} else if kind == seam.StreamToolCompleted {
					event.ToolEvent = &seam.ToolStreamPayload{ToolCallID: blocks[0].ToolResult.ToolCallID}
				}
				f.append(t, cmd, stamp, string(seam.NewOpaqueID()), seam.SchemaStreamEvent, event)
				frameSequence++
			}
			appendTurn := func(turn seam.WorkingTurn) {
				if stage == "first_round_no_journal" {
					return // the crash came before the first round boundary
				}
				tx, err := f.ledger.BeginWrite(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if err = insertWorkingTurnTx(ctx, tx, cmd.OperationID, turn); err != nil {
					tx.Rollback()
					t.Fatal(err)
				}
				if err = tx.Commit(); err != nil {
					t.Fatal(err)
				}
			}
			text := seam.ContentBlock{Type: seam.ContentBlockText, Text: "same words"}
			call := seam.ContentBlock{Type: seam.ContentBlockToolUse, ToolCall: &seam.ToolCall{ID: "old-call", Name: "lookup", Arguments: json.RawMessage(`{}`)}}
			oldResult := seam.ContentBlock{Type: seam.ContentBlockToolResult, ToolResult: &seam.ToolResult{ToolCallID: "old-call", Content: seam.TextContent("old result")}}
			appendEvent(seam.StreamContentDelta, text)
			if stage == "completion_before_checkpoint" {
				appendEvent(seam.StreamToolStarted, call)
				appendEvent(seam.StreamToolCompleted, oldResult)
			}
			appendTurn(seam.WorkingTurn{Sequence: 1, Role: seam.WorkingTurnAssistant, SourceUsageAttemptID: "retained-round",
				Content: seam.Content{Blocks: []seam.ContentBlock{text, call}}})
			if stage != "completion_before_checkpoint" {
				appendEvent(seam.StreamToolStarted, call)
				appendEvent(seam.StreamToolCompleted, oldResult)
				appendTurn(seam.WorkingTurn{Sequence: 2, Role: seam.WorkingTurnUser, SourceUsageAttemptID: "retained-round", Content: seam.Content{Blocks: []seam.ContentBlock{oldResult}}})
				appendTurn(seam.WorkingTurn{Sequence: 3, Role: seam.WorkingTurnUser, SourceUsageAttemptID: "retained-round", Content: seam.TextContent("keep this steering"),
					ControlLinks: []seam.WorkingTurnControlLink{{CommandID: "exact-steer-command", ReceiptID: "exact-steer-receipt", QueueSequence: 1, Boundary: "tool_round", DeliveryUsageAttemptID: "retained-round"}}})
			}
			if stage == "legacy_no_checkpoint" {
				tx, _ := f.ledger.BeginWrite(ctx)
				if _, err = tx.Exec(ctx, `UPDATE live_control_working_turns SET source_frame_sequence=NULL WHERE operation_id=? AND role='assistant'`, cmd.OperationID); err != nil {
					t.Fatal(err)
				}
				if err = tx.Commit(); err != nil {
					t.Fatal(err)
				}
			}
			// Equal new text must survive; equality is not a deduplication signal.
			appendEvent(seam.StreamContentDelta, text)
			imageURI := "gormlin-objects://sha256/aa/aa/" + strings.Repeat("a", 64)
			newCall := seam.ContentBlock{Type: seam.ContentBlockToolUse, ToolCall: &seam.ToolCall{ID: "new-call", Name: "screenshot", Arguments: json.RawMessage(`{}`)}}
			newResult := seam.ContentBlock{Type: seam.ContentBlockToolResult, ToolResult: &seam.ToolResult{ToolCallID: "new-call", Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockImage, URI: imageURI, MediaType: "image/png", Size: 32}}}}}
			appendEvent(seam.StreamToolStarted, newCall)
			appendEvent(seam.StreamToolCompleted, newResult)
			for range 2 {
				if settled, err := f.store.healActiveDispatch(ctx, string(cmd.OperationID)); err != nil || !settled {
					t.Fatalf("settlement=%v err=%v", settled, err)
				}
			}
			transcript, err := f.store.LoadTranscript(ctx, cmd.ConversationID)
			if err != nil || len(transcript.Entries) != 1 || transcript.Conversation.Generation != f.route.Generation+1 {
				t.Fatalf("partial head not committed once: %+v err=%v", transcript, err)
			}
			working := transcript.Entries[0].WorkingTurns
			if working == nil || working.Turns[0].Content.Blocks[0].Text != "accepted input" {
				t.Fatal("preferred provider history lost accepted input")
			}
			calls, results := map[seam.OpaqueID]int{}, map[seam.OpaqueID]int{}
			var texts strings.Builder
			imageRetained, steeringRetained := false, stage == "completion_before_checkpoint" || stage == "first_round_no_journal"
			for _, turn := range working.Turns[1:] {
				if len(turn.ControlLinks) > 0 {
					steeringRetained = turn.ControlLinks[0].CommandID == "exact-steer-command" && turn.Content.Blocks[0].Text == "keep this steering"
				}
				for _, block := range turn.Content.Blocks {
					if block.ToolResult != nil && turn.Role != seam.WorkingTurnUser {
						t.Fatalf("tool result %s replays in a %s turn", block.ToolResult.ToolCallID, turn.Role)
					}
					texts.WriteString(block.Text)
					if block.ToolCall != nil {
						calls[block.ToolCall.ID]++
					}
					if block.ToolResult != nil {
						results[block.ToolResult.ToolCallID]++
						if block.ToolResult.ToolCallID == "new-call" {
							imageRetained = block.ToolResult.Content.Blocks[0].URI == imageURI
						}
					}
				}
			}
			wantTextCopies := 2
			if stage == "legacy_no_checkpoint" {
				wantTextCopies = 3
				if !strings.Contains(texts.String(), "overlap and ordering") {
					t.Fatal("legacy overlap was presented as exact order")
				}
			}
			if strings.Count(texts.String(), "same words") != wantTextCopies || !strings.Contains(texts.String(), "request will not be replayed") ||
				!imageRetained || !steeringRetained || calls["old-call"] != 1 || results["old-call"] != 1 || calls["new-call"] != 1 || results["new-call"] != 1 {
				t.Fatalf("preferred context lost/duplicated retained work: calls=%v results=%v image=%v steering=%v text=%q", calls, results, imageRetained, steeringRetained, texts.String())
			}
		})
	}
}

func enableFixtureTranscriptFiles(t *testing.T, f partialHydrationFixture) {
	t.Helper()
	ctx := context.Background()
	tx, err := f.ledger.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range TranscriptFileMigration().SQL {
		if _, err := tx.Exec(ctx, statement); err != nil {
			_ = tx.Rollback()
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := f.store.EnableTranscriptFiles(ctx, filepath.Join(t.TempDir(), "transcripts")); err != nil {
		t.Fatal(err)
	}
}
