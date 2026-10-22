package actionlog

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func retainedFixture(t *testing.T) *ledger.Ledger {
	t.Helper()
	ctx := context.Background()
	l, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "actions.db"), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, statement := range []string{
		`CREATE TABLE dispatch_intents(operation_id TEXT PRIMARY KEY,conversation_id TEXT NOT NULL,state TEXT NOT NULL)`,
		`CREATE TABLE conversation_frames(conversation_sequence INTEGER PRIMARY KEY,operation_id TEXT NOT NULL,conversation_id TEXT NOT NULL,schema_version TEXT NOT NULL,payload_json TEXT NOT NULL,created_at TEXT NOT NULL)`,
		`INSERT INTO dispatch_intents VALUES('op-failed','conversation-a','failed'),('op-other','conversation-b','completed')`,
	} {
		if _, err := tx.Exec(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	insert := func(seq int, op, conversation string, event seam.StreamEvent) {
		body, err := json.Marshal(event)
		if err != nil {
			t.Fatal(err)
		}
		_, err = tx.Exec(ctx, `INSERT INTO conversation_frames VALUES(?,?,?,?,?,?)`, seq, op, conversation,
			seam.SchemaStreamEvent, string(body), "2026-09-23T08:00:00Z")
		if err != nil {
			t.Fatal(err)
		}
	}
	insert(0, "op-failed", "conversation-a", seam.StreamEvent{EventType: seam.StreamToolStarted,
		Delta: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolUse,
			Data: json.RawMessage(`{"tool_call_id":"call-fs","name":"fs","arguments":{"action":"read"}}`)}}}})
	insert(1, "op-failed", "conversation-a", seam.StreamEvent{EventType: seam.StreamToolStarted,
		ToolEvent: &seam.ToolStreamPayload{ToolCallID: "call-fs", Name: "fs",
			Arguments: json.RawMessage(`{"action":"read","path":"/workspace/readme","api_key":"secret-value","command":"Bearer abcdefghijklmnop"}`)}})
	insert(2, "op-failed", "conversation-a", seam.StreamEvent{EventType: seam.StreamToolCompleted,
		ToolEvent: &seam.ToolStreamPayload{ToolCallID: "call-fs", Result: &seam.ToolResult{
			ToolCallID: "call-fs", Content: seam.TextContent(`{"status":"read","token":"secret-value","path":"/workspace/readme"}`)}}})
	insert(3, "op-failed", "conversation-a", seam.StreamEvent{EventType: seam.StreamToolStarted,
		ToolEvent: &seam.ToolStreamPayload{ToolCallID: "call-browser", Name: "browser", Arguments: json.RawMessage(`{"action":"read_page"}`)}})
	insert(4, "op-other", "conversation-b", seam.StreamEvent{EventType: seam.StreamToolStarted,
		ToolEvent: &seam.ToolStreamPayload{ToolCallID: "call-other", Name: "exec", Arguments: json.RawMessage(`{"command":"pwd"}`)}})
	insert(5, "op-failed", "conversation-a", seam.StreamEvent{EventType: seam.StreamToolStarted,
		Delta: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolUse,
			Data: json.RawMessage(`{"tool_call_id":"call-requested","name":"browser","arguments":{"action":"navigate"}}`)}}}})
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return l
}

func TestRetainedFailedTurnAndConversationScope(t *testing.T) {
	l := retainedFixture(t)
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: "op-failed", ToolCallID: "query"})
	h := Handler(l)
	listed, err := h(ctx, tools.ToolCall{ID: "query", Arguments: json.RawMessage(`{"action":"list"}`)})
	if err != nil {
		t.Fatal(err)
	}
	var got page
	if len(listed.Blocks) != 1 || listed.Blocks[0].Type != tools.BlockTypeJSON {
		t.Fatalf("structured result block = %+v", listed.Blocks)
	}
	if err := json.Unmarshal(listed.Blocks[0].Data, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Actions) != 3 || got.Actions[0].CallID != "call-requested" || got.Actions[0].Observation != "provider_requested_only" ||
		got.Actions[0].ResultState != "unknown" || got.Actions[1].Tool != "browser" || got.Actions[1].ResultState != "unknown" ||
		got.Actions[2].Tool != "fs" || got.Actions[2].ResultState != "completed" || got.Actions[2].TurnState != "failed" {
		t.Fatalf("failed-turn actions = %+v", got.Actions)
	}
	first, err := h(ctx, tools.ToolCall{ID: "query", Arguments: json.RawMessage(`{"action":"list","limit":2}`)})
	if err != nil {
		t.Fatal(err)
	}
	var firstPage page
	if err := json.Unmarshal(first.Blocks[0].Data, &firstPage); err != nil {
		t.Fatal(err)
	}
	if firstPage.NextSequence == nil || *firstPage.NextSequence != 3 {
		t.Fatalf("first page cursor = %+v", firstPage.NextSequence)
	}
	second, err := h(ctx, tools.ToolCall{ID: "query", Arguments: json.RawMessage(`{"action":"list","limit":1,"before_sequence":3}`)})
	if err != nil {
		t.Fatal(err)
	}
	var secondPage page
	if err := json.Unmarshal(second.Blocks[0].Data, &secondPage); err != nil {
		t.Fatal(err)
	}
	if len(secondPage.Actions) != 1 || secondPage.Actions[0].CallID != "call-fs" || secondPage.NextSequence != nil {
		t.Fatalf("second page = %+v", secondPage)
	}
	if strings.Contains(listed.Content, "secret-value") || strings.Contains(listed.Content, "abcdefghijklmnop") {
		t.Fatal("list exposed retained credentials")
	}
	if strings.HasPrefix(listed.Content, "{") || !strings.Contains(listed.Content, "result unknown; execution not observed") ||
		!strings.Contains(listed.Content, "completed") {
		t.Fatalf("list is not readable: %q", listed.Content)
	}
	detailed, err := h(ctx, tools.ToolCall{ID: "query", Arguments: json.RawMessage(`{"action":"detail","start_sequence":1}`)})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(detailed.Content, "/workspace/readme") || strings.Contains(detailed.Content, "secret-value") ||
		strings.Contains(detailed.Content, "abcdefghijklmnop") {
		t.Fatalf("detail redaction = %s", detailed.Content)
	}
	if strings.HasPrefix(detailed.Content, "{") || !strings.Contains(detailed.Content, "Arguments:") ||
		!strings.Contains(detailed.Content, "Result: completed") {
		t.Fatalf("detail is not readable: %q", detailed.Content)
	}
	if _, err := h(ctx, tools.ToolCall{ID: "query", Arguments: json.RawMessage(`{"action":"detail","start_sequence":4}`)}); err == nil {
		t.Fatal("cross-conversation detail was admitted")
	}
}

func TestHostIdentityRequired(t *testing.T) {
	l := retainedFixture(t)
	h := Handler(l)
	if _, err := h(context.Background(), tools.ToolCall{ID: "query", Arguments: json.RawMessage(`{"action":"list"}`)}); err == nil {
		t.Fatal("unbound caller was admitted")
	}
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: "op-failed", ToolCallID: "other"})
	if _, err := h(ctx, tools.ToolCall{ID: "query", Arguments: json.RawMessage(`{"action":"list"}`)}); err == nil {
		t.Fatal("mismatched tool call identity was admitted")
	}
}

func TestTypedProviderProposalAppearsOnceInRecentActions(t *testing.T) {
	l := retainedFixture(t)
	ctx := context.Background()
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, item := range []struct {
		sequence int
		event    seam.StreamEvent
	}{
		{6, seam.StreamEvent{EventType: seam.StreamToolStarted,
			Delta: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolUse,
				ToolCall: &seam.ToolCall{ID: "openai-only", Name: "browser", Arguments: json.RawMessage(`{"action":"read_page"}`)}}}}}},
		{7, seam.StreamEvent{EventType: seam.StreamToolStarted,
			Delta: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolUse,
				ToolCall: &seam.ToolCall{ID: "openai-executed", Name: "fs", Arguments: json.RawMessage(`{"action":"read"}`)}}}}}},
		{8, seam.StreamEvent{EventType: seam.StreamToolStarted,
			ToolEvent: &seam.ToolStreamPayload{ToolCallID: "openai-executed", Name: "fs", Arguments: json.RawMessage(`{"action":"read"}`)}}},
	} {
		body, err := json.Marshal(item.event)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = tx.Exec(ctx, `INSERT INTO conversation_frames VALUES(?,?,?,?,?,?)`, item.sequence,
			"op-failed", "conversation-a", seam.SchemaStreamEvent, string(body), "2026-09-23T08:00:00Z"); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	caller := tools.WithExecutionContext(ctx, tools.ExecutionContext{OperationID: "op-failed", ToolCallID: "query"})
	result, err := Handler(l)(caller, tools.ToolCall{ID: "query", Arguments: json.RawMessage(`{"action":"list","limit":10}`)})
	if err != nil {
		t.Fatal(err)
	}
	var got page
	if err := json.Unmarshal(result.Blocks[0].Data, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Actions) != 5 || got.Actions[0].CallID != "openai-executed" ||
		got.Actions[0].Observation != "tool_started" || got.Actions[1].CallID != "openai-only" ||
		got.Actions[1].Observation != "provider_requested_only" || got.Actions[1].ResultState != "unknown" {
		t.Fatalf("typed proposal projection = %+v", got.Actions)
	}
}
