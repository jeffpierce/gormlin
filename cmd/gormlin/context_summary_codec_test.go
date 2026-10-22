package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestAnthropicSummaryIsConversationDataAndPreparationHasNoTools(t *testing.T) {
	const marker = "summary-only-marker-4815"
	codec := anthropicRequestCodec{maxTokens: 512, definitions: func() []tools.ToolDefinition {
		return []tools.ToolDefinition{{Name: "must_not_execute", InputSchema: json.RawMessage(`{"type":"object"}`)}}
	}}
	for _, working := range []bool{false, true} {
		req := seam.DispatchRequest{ContextSummary: marker, Purpose: "context_compaction",
			Binding: seam.BindingCoordinate{VendorModelID: "claude-haiku-5-5"},
			Command: seam.SendCommand{Input: seam.TextContent("current question")}}
		if working {
			req.WorkingTurns = &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{{Role: seam.WorkingTurnUser, Content: req.Command.Input}}}
		}
		wire, err := codec.EncodeBody(req)
		if err != nil {
			t.Fatal(err)
		}
		var body struct {
			Messages []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
			System json.RawMessage   `json:"system"`
			Tools  []json.RawMessage `json:"tools"`
		}
		if err := json.Unmarshal(wire, &body); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(body.System), marker) || strings.Count(string(wire), marker) != 1 ||
			len(body.Messages) != 1 || body.Messages[0].Role != "user" || !strings.Contains(string(body.Messages[0].Content), marker) {
			t.Fatalf("working=%v: summary was lost, duplicated or promoted out of conversation data", working)
		}
		if len(body.Tools) != 0 {
			t.Fatal("context preparation exposed executable tools")
		}
		if len(req.Command.Input.Blocks) != 1 || req.Command.Input.Blocks[0].Text != "current question" ||
			(working && len(req.WorkingTurns.Turns[0].Content.Blocks) != 1) {
			t.Fatal("provider projection changed accepted input or working journal")
		}
	}
}
