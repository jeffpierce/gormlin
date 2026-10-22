package main

import (
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestAnthropicCodecUsesAcceptedToolSnapshotAndOmitsToolsForSummary(t *testing.T) {
	codec := anthropicRequestCodec{maxTokens: 512, definitions: func() []tools.ToolDefinition {
		panic("live tool catalog must not replace the accepted request snapshot")
	}}
	accepted := seam.ToolDefinition{Name: "accepted_old_tool", Description: "accepted description",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"old":{"type":"string"}}}`)}
	base := seam.DispatchRequest{Binding: seam.BindingCoordinate{VendorModelID: "claude-haiku-5-5"},
		Command:   seam.SendCommand{Input: seam.TextContent("hello")},
		HostTools: &seam.HostToolControl{Definitions: []seam.ToolDefinition{accepted}}}

	wire, err := codec.EncodeBody(base)
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Tools []struct {
			Name        string          `json:"name"`
			Description string          `json:"description"`
			InputSchema json.RawMessage `json:"input_schema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(wire, &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Tools) != 1 || body.Tools[0].Name != accepted.Name ||
		body.Tools[0].Description != accepted.Description || string(body.Tools[0].InputSchema) != string(accepted.InputSchema) {
		t.Fatalf("provider tools did not match accepted host snapshot: %+v", body.Tools)
	}

	base.Purpose = "context_compaction"
	wire, err = codec.EncodeBody(base)
	if err != nil {
		t.Fatal(err)
	}
	body.Tools = nil
	if err := json.Unmarshal(wire, &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Tools) != 0 {
		t.Fatalf("context summary exposed tools: %+v", body.Tools)
	}
}
