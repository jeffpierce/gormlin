package anthropic

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type thinkingSink struct{ events []seam.StreamEvent }

func (s *thinkingSink) Emit(e seam.StreamEvent) error { s.events = append(s.events, e); return nil }

func thinkingBinding() seam.BindingCoordinate {
	return seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route",
		RouteTypeID: "anthropic-api", RouteGeneration: 3, VendorModelID: "claude-opus-5-5", ExecutionMode: seam.ExecutionModeOrdinary}
}

func adaptiveCapabilities(supported bool) *seam.ModelCapabilities {
	return &seam.ModelCapabilities{Thinking: &seam.ModelThinkingCapability{Types: map[string]seam.ModelCapabilitySupport{
		"adaptive": {Supported: &supported},
	}}}
}

func thinkingTrace(signature bool) string {
	frames := []string{
		`event: message_start` + "\n" + `data: {"type":"message_start","message":{"id":"msg-1","usage":{}}}`,
		`event: content_block_start` + "\n" + `data: {"index":0,"content_block":{"type":"thinking","thinking":""}}`,
		`event: content_block_delta` + "\n" + `data: {"index":0,"delta":{"type":"thinking_delta","thinking":"a short summary"}}`,
	}
	if signature {
		frames = append(frames, `event: content_block_delta`+"\n"+`data: {"index":0,"delta":{"type":"signature_delta","signature":"signed-opaque"}}`)
	}
	frames = append(frames,
		`event: content_block_stop`+"\n"+`data: {"index":0}`,
		`event: content_block_start`+"\n"+`data: {"index":1,"content_block":{"type":"text","text":"before "}}`,
		`event: content_block_delta`+"\n"+`data: {"index":1,"delta":{"type":"text_delta","text":"tool"}}`,
		`event: content_block_stop`+"\n"+`data: {"index":1}`,
		`event: content_block_start`+"\n"+`data: {"index":2,"content_block":{"type":"redacted_thinking","data":"sealed-data"}}`,
		`event: content_block_stop`+"\n"+`data: {"index":2}`,
		`event: content_block_start`+"\n"+`data: {"index":3,"content_block":{"type":"tool_use","id":"tool-1","name":"lookup","input":{}}}`,
		`event: content_block_delta`+"\n"+`data: {"index":3,"delta":{"type":"input_json_delta","partial_json":"{\"query\":\"x\"}"}}`,
		`event: content_block_stop`+"\n"+`data: {"index":3}`,
		`event: message_delta`+"\n"+`data: {"delta":{"stop_reason":"tool_use"}}`,
		`event: message_stop`+"\n"+`data: {"type":"message_stop"}`)
	return strings.Join(frames, "\n\n") + "\n\n"
}

func TestThinkingSignatureAndOrderedToolTurnRoundTrip(t *testing.T) {
	binding := thinkingBinding()
	var sink thinkingSink
	result, err := NewSSECodec(nil).Decode(WithAssistantBinding(context.Background(), binding), strings.NewReader(thinkingTrace(true)), "stream", &sink)
	if err != nil {
		t.Fatal(err)
	}
	if result.AssistantContent == nil || len(result.AssistantContent.Blocks) != 4 || len(result.ToolCalls) != 1 {
		t.Fatalf("lost signed parts or tool call: %+v", result)
	}
	blocks := result.AssistantContent.Blocks
	if blocks[0].Type != seam.ContentBlockReasoning || blocks[0].Text != "a short summary" || blocks[0].ProviderPart == nil || blocks[0].ProviderPart.Signature != "signed-opaque" || blocks[0].ProviderPart.Format != seam.AnthropicThinkingSignatureV1 ||
		blocks[1].Type != seam.ContentBlockText || blocks[1].Text != "before tool" ||
		blocks[2].ProviderPart == nil || blocks[2].ProviderPart.Format != seam.AnthropicRedactedThinkingV1 || blocks[2].ProviderPart.Signature != "sealed-data" ||
		blocks[3].ToolCall == nil || blocks[3].ToolCall.ID != "tool-1" {
		t.Fatalf("assistant parts changed order or identity: %+v", blocks)
	}
	if len(sink.events) == 0 || sink.events[0].EventType != seam.StreamReasoningDelta {
		t.Fatal("summary was not streamed for display")
	}
	request, err := testBuildAPIRequest(RequestInput{Model: binding.VendorModelID, Binding: binding, Capabilities: adaptiveCapabilities(true), Effort: "high", MaxTokens: 4096,
		EnablePromptCache: true, Messages: []Turn{{Role: "assistant", Content: *result.AssistantContent},
			{Role: "user", Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolResult,
				ToolResult: &seam.ToolResult{ToolCallID: "tool-1", Content: seam.TextContent("done")}}}}}}})
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Thinking     struct{ Type, Display string } `json:"thinking"`
		OutputConfig struct{ Effort string }        `json:"output_config"`
		Messages     []struct {
			Role    string
			Content []map[string]json.RawMessage
		} `json:"messages"`
	}
	if err := json.Unmarshal(request, &wire); err != nil {
		t.Fatal(err)
	}
	if wire.Thinking.Type != "adaptive" || wire.Thinking.Display != "summarized" || wire.OutputConfig.Effort != "high" {
		t.Fatalf("thinking request omitted: %s", request)
	}
	if len(wire.Messages) != 2 || len(wire.Messages[0].Content) != 4 || len(wire.Messages[1].Content) != 1 {
		t.Fatalf("tool round trip changed part order: %s", request)
	}
	for i, want := range []string{"thinking", "text", "redacted_thinking", "tool_use"} {
		var got string
		if err := json.Unmarshal(wire.Messages[0].Content[i]["type"], &got); err != nil || got != want {
			t.Fatalf("block %d type %q, want %q", i, got, want)
		}
	}
	if string(wire.Messages[0].Content[0]["signature"]) != `"signed-opaque"` || string(wire.Messages[0].Content[2]["data"]) != `"sealed-data"` {
		t.Fatal("opaque thinking state not returned unchanged")
	}
}

func TestThinkingRejectsMissingSignatureAndWrongRoute(t *testing.T) {
	binding := thinkingBinding()
	var sink thinkingSink
	if _, err := NewSSECodec(nil).Decode(WithAssistantBinding(context.Background(), binding), strings.NewReader(thinkingTrace(false)), "stream", &sink); err == nil || !strings.Contains(err.Error(), "signature") {
		t.Fatalf("missing signature accepted: %v", err)
	}
	if _, err := NewSSECodec(nil).Decode(context.Background(), strings.NewReader(thinkingTrace(true)), "stream", &sink); err == nil || !strings.Contains(err.Error(), "binding") {
		t.Fatalf("unbound signature accepted: %v", err)
	}
	part := seam.ContentBlock{Type: seam.ContentBlockReasoning, Text: "summary", ProviderPart: &seam.ProviderPartState{Format: seam.AnthropicThinkingSignatureV1, Binding: binding, Signature: "sig"}}
	other := binding
	other.AccountID = "other"
	if _, err := testBuildAPIRequest(RequestInput{Model: binding.VendorModelID, Binding: other, MaxTokens: 128, Messages: []Turn{{Role: "assistant", Content: seam.Content{Blocks: []seam.ContentBlock{part}}}}}); err == nil {
		t.Fatal("cross-account thinking replay accepted")
	}
	if _, err := testBuildAPIRequest(RequestInput{Model: binding.VendorModelID, Binding: binding, MaxTokens: 128, Messages: []Turn{{Role: "assistant", Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockReasoning, Text: "unsigned"}}}}}}); err == nil {
		t.Fatal("unsigned summary replayed as text")
	}
	if _, err := testBuildAPIRequest(RequestInput{Model: binding.VendorModelID, Binding: binding, MaxTokens: 128, Messages: []Turn{{Role: "user", Content: seam.Content{Blocks: []seam.ContentBlock{part}}}}}); err == nil {
		t.Fatal("signed thinking accepted outside assistant role")
	}
}

func TestAcceptedAgentThinkingTypeUsesSupportedWireWithoutChangingEffort(t *testing.T) {
	binding := thinkingBinding()
	temperature := 1.0
	wire, err := testBuildAPIRequest(RequestInput{Model: binding.VendorModelID, Binding: binding,
		Capabilities: adaptiveCapabilities(true), Effort: "medium", MaxTokens: 1024, Temperature: &temperature,
		RequestSettings: &seam.ModelRequestSettings{RequestedEffort: "medium", Effort: "medium", EffortMode: seam.ModelEffortExplicit,
			MaxTokens: 1024, Temperature: &temperature, Thinking: "adaptive"},
		Messages: []Turn{{Role: "user", Content: seam.TextContent("hello")}}})
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Thinking struct {
			Type string `json:"type"`
		} `json:"thinking"`
		OutputConfig struct {
			Effort string `json:"effort"`
		} `json:"output_config"`
	}
	if err := json.Unmarshal(wire, &body); err != nil {
		t.Fatal(err)
	}
	if body.Thinking.Type != "adaptive" || body.OutputConfig.Effort != "medium" {
		t.Fatalf("agent thinking preference changed or suppressed effort: %s", wire)
	}
}

func TestExplicitEffortIsPreservedEvenWhenItMatchesVendorDefault(t *testing.T) {
	temperature := 1.0
	binding := thinkingBinding()
	binding.VendorModelID = "future-model-9"
	raw, err := testBuildAPIRequest(RequestInput{Model: binding.VendorModelID, Binding: binding, Capabilities: adaptiveCapabilities(true),
		Effort: "medium", Temperature: &temperature, MaxTokens: 1024,
		Messages: []Turn{{Role: "user", Content: seam.TextContent("hello")}}})
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	var output struct{ Effort string }
	if err := json.Unmarshal(body["output_config"], &output); err != nil {
		t.Fatal(err)
	}
	if body["temperature"] != nil || output.Effort != "medium" || body["thinking"] == nil {
		t.Fatalf("default controls changed the adaptive request: %s", raw)
	}
}

func TestHaiku55AndSonnet55EncodeDocumentedEfforts(t *testing.T) {
	temperature := 1.0
	for _, model := range []string{"vendor-model-alpha", "vendor-model-beta"} {
		binding := thinkingBinding()
		binding.VendorModelID = model
		for _, effort := range []string{"low", "medium", "high", "xhigh", "max"} {
			t.Run(model+"/"+effort, func(t *testing.T) {
				raw, err := testBuildAPIRequest(RequestInput{Model: model, Binding: binding, Capabilities: adaptiveCapabilities(true), Effort: effort,
					Temperature: &temperature, MaxTokens: 1024,
					Messages: []Turn{{Role: "user", Content: seam.TextContent("hello")}}})
				if err != nil {
					t.Fatal(err)
				}
				var body map[string]json.RawMessage
				if err := json.Unmarshal(raw, &body); err != nil {
					t.Fatal(err)
				}
				var thinking struct{ Type, Display string }
				var output struct{ Effort string }
				if err := json.Unmarshal(body["thinking"], &thinking); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal(body["output_config"], &output); err != nil {
					t.Fatal(err)
				}
				if thinking.Type != "adaptive" || thinking.Display != "summarized" || output.Effort != effort || body["temperature"] != nil {
					t.Fatalf("unexpected request controls: %s", raw)
				}
			})
		}
		t.Run(model+"/provider-default", func(t *testing.T) {
			raw, err := testBuildAPIRequest(RequestInput{Model: model, Binding: binding, Capabilities: adaptiveCapabilities(true), Temperature: &temperature,
				MaxTokens: 1024, Messages: []Turn{{Role: "user", Content: seam.TextContent("hello")}}})
			if err != nil {
				t.Fatal(err)
			}
			var body map[string]json.RawMessage
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Fatal(err)
			}
			var thinking struct{ Type, Display string }
			if err := json.Unmarshal(body["thinking"], &thinking); err != nil {
				t.Fatal(err)
			}
			if thinking.Type != "adaptive" || thinking.Display != "summarized" || body["output_config"] != nil || body["temperature"] != nil {
				t.Fatalf("provider defaults were changed: %s", raw)
			}
		})
	}
}

func TestUnknownOrFalseAdaptiveObservationDoesNotInventThinkingButKeepsEffort(t *testing.T) {
	for name, caps := range map[string]*seam.ModelCapabilities{
		"missing": nil,
		"unknown": {Thinking: &seam.ModelThinkingCapability{Types: map[string]seam.ModelCapabilitySupport{
			"adaptive": {},
		}}},
		"false": adaptiveCapabilities(false),
	} {
		t.Run(name, func(t *testing.T) {
			binding := thinkingBinding()
			// A model that still accepts sampling: an unlisted model gets no
			// temperature at all (request_sampling.go), whatever its capabilities.
			binding.VendorModelID = "claude-haiku-4-5-20251001"
			temperature := 0.7
			raw, err := testBuildAPIRequest(RequestInput{Model: binding.VendorModelID, Binding: binding,
				Capabilities: caps, Effort: "future_effort", Temperature: &temperature, MaxTokens: 128,
				Messages: []Turn{{Role: "user", Content: seam.TextContent("hello")}}})
			if err != nil {
				t.Fatal(err)
			}
			var body map[string]json.RawMessage
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Fatal(err)
			}
			var output struct{ Effort string }
			if err := json.Unmarshal(body["output_config"], &output); err != nil {
				t.Fatal(err)
			}
			if body["thinking"] != nil || output.Effort != "future_effort" || string(body["temperature"]) != "0.7" {
				t.Fatalf("unknown capability changed request controls: %s", raw)
			}
		})
	}
}

func TestProviderDefaultEffortIsNeverEncoded(t *testing.T) {
	binding := thinkingBinding()
	binding.VendorModelID = "future-model"
	raw, err := testBuildAPIRequest(RequestInput{Model: binding.VendorModelID, Binding: binding, Effort: seam.ProviderDefaultEffort,
		MaxTokens: 128, Messages: []Turn{{Role: "user", Content: seam.TextContent("hello")}}})
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	if body["output_config"] != nil {
		t.Fatalf("provider_default leaked into native request: %s", raw)
	}
}
