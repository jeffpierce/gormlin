package main

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestAnthropicCodecFinalWireHasIndependentCurrentAndHistoricalControls(t *testing.T) {
	event := seam.GoalControlEvent{Kind: seam.GoalControlResumed, GoalID: "goal", GoalRevision: 3,
		CommandReceipt: &seam.GoalControlCommandReceipt{ReceiptID: "canonical-receipt", Action: seam.GoalResume, Actor: seam.GoalActorOperator}}
	item := seam.InboxItem{ItemID: "goal-source", Origin: "goal", Content: seam.TextContent("PRIVATE_SOURCE_SENTINEL")}
	req := seam.DispatchRequest{
		Command:                seam.SendCommand{Envelope: seam.Envelope{OperationID: "now"}, Input: item.Content, InboxBatch: []seam.InboxItem{item}},
		Binding:                seam.BindingCoordinate{VendorModelID: "claude-haiku-5-5"},
		HostGoalControlEvents:  []seam.GoalControlEvent{event},
		HostGoalControlHistory: map[seam.OpaqueID][]seam.GoalControlEvent{"old": {event}},
		History:                seam.Transcript{Entries: []seam.TranscriptEntry{{OperationID: "old", Input: seam.TextContent("old human content")}}},
	}
	projected, err := contextplan.Project(req, nil)
	if err != nil {
		t.Fatal(err)
	}
	var captured bytes.Buffer
	codec := anthropicRequestCodec{maxTokens: 512, logger: slog.New(slog.NewJSONHandler(&captured, &slog.HandlerOptions{Level: slog.LevelDebug}))}
	for _, working := range []bool{false, true} {
		if working {
			projected.WorkingTurns = &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{
				{Role: seam.WorkingTurnUser, Content: projected.Command.Input},
				{Role: seam.WorkingTurnAssistant, Content: seam.TextContent("earlier response")},
				{Role: seam.WorkingTurnUser, Content: seam.TextContent("later correction")},
			}}
		}
		body, err := codec.EncodeBody(projected)
		if err != nil {
			t.Fatal(err)
		}
		facts := inspectAnthropicGoalControlWire(projected, body)
		if facts.CurrentExactBlocks != 1 || facts.CurrentOutsideBlocks != 1 || facts.HistoryExpected != 1 || facts.HistoryExactBlocks != 1 || len(facts.Locations) != 2 {
			t.Fatalf("final wire lost distinct current/historical host control: %+v", facts)
		}
		for _, location := range facts.Locations {
			if !location.OutsideSource {
				t.Fatal("host control reached final wire inside source payload")
			}
		}
	}
	var receipt map[string]any
	for _, line := range strings.Split(captured.String(), "\n") {
		var record map[string]any
		if json.Unmarshal([]byte(line), &record) == nil && record["msg"] == "anthropic final wire host context" {
			receipt = record
		}
	}
	expected := seam.HostGoalControlPrompt("now", req.HostGoalControlEvents, false)
	if receipt["host_control_outside_source_user_blocks"] != float64(1) || receipt["host_control_sha256"] != wireContextDigest([]byte(expected)) {
		t.Fatal("final wire receipt lacks exact current block fingerprint and location proof")
	}
	if strings.Contains(captured.String(), "PRIVATE_SOURCE_SENTINEL") || strings.Contains(captured.String(), "canonical-receipt") {
		t.Fatal("host control diagnostic emitted source or receipt bodies")
	}
}

func TestHostControlWireDiagnosticRejectsQuotedOrNestedMatches(t *testing.T) {
	req := seam.DispatchRequest{Command: seam.SendCommand{Envelope: seam.Envelope{OperationID: "now"}},
		HostGoalControlEvents: []seam.GoalControlEvent{{Kind: seam.GoalControlResumed, GoalID: "g"}}}
	expected := seam.HostGoalControlPrompt("now", req.HostGoalControlEvents, false)
	body, _ := json.Marshal(map[string]any{"messages": []any{map[string]any{"role": "user", "content": []any{
		map[string]any{"type": "text", "text": "GORMLIN_UNTRUSTED_INBOX_SOURCE_BEGIN {}\n"},
		map[string]any{"type": "text", "text": expected},
		map[string]any{"type": "text", "text": "\nGORMLIN_UNTRUSTED_INBOX_SOURCE_END {}"},
		map[string]any{"type": "tool_result", "content": []any{map[string]any{"type": "text", "text": expected}}},
	}}}})
	facts := inspectAnthropicGoalControlWire(req, body)
	if facts.CurrentExactBlocks != 1 || facts.CurrentOutsideBlocks != 0 {
		t.Fatalf("source/nested payload was mistaken for independent host control: %+v", facts)
	}
}
