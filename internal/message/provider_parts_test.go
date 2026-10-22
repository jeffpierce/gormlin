package message

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// Protect the changed wire boundary: host correlation must survive the tool
// conversion and persisted JSON without becoming counterfeit provider evidence.
func TestHostToolIdentitySurvivesHostAndDurableWire(t *testing.T) {
	first, source := seam.ToolCallIdentity("")
	second, _ := seam.ToolCallIdentity("")
	if first == "" || first == second || source != seam.ToolCallIDHost {
		t.Fatal("host calls require distinct opaque identities")
	}
	call := toolCallsForRegistry([]seam.ToolCall{{ID: first, IDSource: source, Name: "clock", Arguments: json.RawMessage(`{}`)}})[0]
	raw, err := json.Marshal(toolCallBlock(call))
	if err != nil {
		t.Fatal(err)
	}
	var restored seam.ContentBlock
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	if restored.ToolCall.ID != first || restored.ToolCall.IDSource != source {
		t.Fatal("identity provenance lost")
	}
	fs, sink := newTestSink()
	if err := emitToolStarted(sink, "message", call); err != nil {
		t.Fatal(err)
	}
	if err := emitToolCompleted(sink, "message", call, tools.ToolResult{ToolCallID: string(first), Content: "done"}); err != nil {
		t.Fatal(err)
	}
	_, events, _, _ := fs.snapshot()
	for _, event := range events {
		if event.ProviderItemID != nil || event.ToolEvent.ToolCallID != first {
			t.Fatal("host ID became provider evidence or lost correlation")
		}
	}
	provider, providerSource := seam.ToolCallIdentity("real-provider-id")
	if got := providerToolItemID(tools.ToolCall{ID: string(provider), IDSource: providerSource}); got == nil || *got != "real-provider-id" {
		t.Fatal("provider positive control lost")
	}
}

func TestNewToolPartsCarryOneCanonicalPayload(t *testing.T) {
	call := tools.ToolCall{ID: "call-1", Name: "clock", Arguments: json.RawMessage(`{"timezone":"UTC"}`)}
	result := tools.ToolResult{ToolCallID: call.ID, Content: "12:00 UTC"}
	parts := []seam.ContentBlock{toolCallBlock(call), toolResultBlock(result)}
	for _, part := range parts {
		if part.Text != "" || len(part.Data) != 0 {
			t.Fatalf("tool part duplicates its canonical payload: %+v", part)
		}
	}
	raw, err := json.Marshal(parts)
	if err != nil {
		t.Fatal(err)
	}
	var restored []seam.ContentBlock
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	if restored[0].ToolCall == nil || restored[0].ToolCall.Name != "clock" ||
		string(restored[0].ToolCall.Arguments) != string(call.Arguments) ||
		restored[1].ToolResult == nil || restored[1].ToolResult.ToolCallID != seam.OpaqueID(call.ID) ||
		len(restored[1].ToolResult.Content.Blocks) != 1 ||
		restored[1].ToolResult.Content.Blocks[0].Text != result.Content {
		t.Fatalf("canonical tool payload changed across durable JSON: %+v", restored)
	}
}

func TestSignedPartsKeepExactScopeAndParallelCallOrder(t *testing.T) {
	binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "gemini", RouteGeneration: 1, VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary}
	calls := []seam.ToolCall{{ID: "a", Name: "clock", Arguments: json.RawMessage(`{}`)}, {ID: "b", Name: "clock", Arguments: json.RawMessage(`{}`), Index: 1}}
	content := seam.Content{Blocks: []seam.ContentBlock{
		{Type: seam.ContentBlockToolUse, ToolCall: &calls[0], ProviderPart: &seam.ProviderPartState{Format: seam.GeminiThoughtSignatureV1, Binding: binding, Signature: "opaque"}},
		{Type: seam.ContentBlockToolUse, ToolCall: &calls[1]},
		{Type: seam.ContentBlockText, ProviderPart: &seam.ProviderPartState{Format: seam.GeminiThoughtSignatureV1, Binding: binding, Signature: "empty-part-signature"}},
	}}
	raw, _ := json.Marshal(content)
	var restored seam.Content
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	binding.RouteGeneration++
	if err := validateProviderParts(restored, calls, binding); err != nil {
		t.Fatal(err)
	}
	if len(restored.Blocks) != 3 || restored.Blocks[2].Text != "" || restored.Blocks[2].ProviderPart.Signature != "empty-part-signature" {
		t.Fatal("empty signed boundary lost")
	}
	wrongAccount := binding
	wrongAccount.AccountID = "sibling"
	if validateProviderParts(restored, calls, wrongAccount) == nil {
		t.Fatal("cross-account signed state admitted")
	}
	if validateProviderParts(restored, []seam.ToolCall{calls[1], calls[0]}, binding) == nil {
		t.Fatal("reordered parallel calls admitted")
	}
	if !hasProviderParts(restored, 0) {
		t.Fatal("caller input could inject provider state")
	}
}

func TestLargeGeminiImageSignaturePassesRetentionBounds(t *testing.T) {
	binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "gemini",
		RouteGeneration: 1, VendorModelID: "models/gemini-3.1-flash-image", ExecutionMode: seam.ExecutionModeOrdinary}
	signature := strings.Repeat("s", (8<<20)+1)
	content := seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockImage, ProviderPart: &seam.ProviderPartState{
		Format: seam.GeminiThoughtSignatureV1, Binding: binding, Signature: signature}}}}
	if err := validateProviderParts(content, nil, binding); err != nil {
		t.Fatalf("large image signature refused at retention: %v", err)
	}
	raw, err := json.Marshal(content)
	if err != nil {
		t.Fatal(err)
	}
	var restored seam.Content
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	if restored.Blocks[0].ProviderPart.Signature != signature {
		t.Fatal("canonical image signature changed during durable JSON round-trip")
	}
}

func TestAnthropicSignedThinkingRequiresExactRouteAndReasoningBlock(t *testing.T) {
	binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "anthropic", RouteGeneration: 1, VendorModelID: "claude-opus-5-5", ExecutionMode: seam.ExecutionModeOrdinary}
	part := seam.ProviderPartState{Format: seam.AnthropicThinkingSignatureV1, Binding: binding, Signature: "signed"}
	content := seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockReasoning, Text: "summary", ProviderPart: &part}}}
	if err := validateProviderParts(content, nil, binding); err != nil {
		t.Fatal(err)
	}
	otherRoute := binding
	otherRoute.RouteInstanceID = "sibling"
	if validateProviderParts(content, nil, otherRoute) == nil {
		t.Fatal("cross-route thinking state admitted")
	}
	content.Blocks[0].Type = seam.ContentBlockText
	if validateProviderParts(content, nil, binding) == nil {
		t.Fatal("signed thinking carried by ordinary text")
	}
	content.Blocks[0].Type = seam.ContentBlockReasoning
	part.Format = seam.AnthropicRedactedThinkingV1
	if validateProviderParts(content, nil, binding) == nil {
		t.Fatal("redacted thinking displayed as text")
	}
}

type canonicalContentAdapter struct{ seam.ProviderAdapter }

func (canonicalContentAdapter) OwnsAssistantContent() bool { return true }

func TestIncompleteCanonicalTurnDoesNotReplayPresentation(t *testing.T) {
	partial := seam.TextContent("partial unsigned output").Blocks
	failed := seam.DispatchOutcome{StopReason: seam.StopReasonCancelled}
	if len(ordinaryFinalBlocks(canonicalContentAdapter{}, failed, partial)) != 0 {
		t.Fatal("partial presentation entered canonical continuation")
	}
	if len(ordinaryFinalBlocks(nil, failed, partial)) != len(partial) {
		t.Fatal("legacy adapter behavior changed")
	}
	if len(partial) != 1 || partial[0].Text != "partial unsigned output" {
		t.Fatal("visible partial evidence was discarded")
	}
}
