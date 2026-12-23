// Package switchtest is test support for the provider adapters: made-up chat
// histories as Gemini, OpenAI and Claude leave them behind, and the check that
// an adapter carries their plain content without the other provider's opaque
// parts (seam.ProviderPartState).
package switchtest

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Sources are the providers that attach parts to a history.
var Sources = []string{"gemini", "openai", "anthropic"}

// ImageData is the base64 body of the image in the Gemini history.
const ImageData = "cG5nIQ=="

var formats = []string{seam.GeminiThoughtSignatureV1, seam.AnthropicThinkingSignatureV1,
	seam.AnthropicRedactedThinkingV1, seam.OpenAIEncryptedReasoningV1}

// Binding is the made-up route a source's parts are sealed to.
func Binding(source string) seam.BindingCoordinate {
	b := seam.BindingCoordinate{ModelBindingID: seam.OpaqueID("binding-" + source), AccountID: seam.OpaqueID("account-" + source),
		RouteInstanceID: seam.OpaqueID("route-" + source), ExecutionMode: seam.ExecutionModeOrdinary}
	switch source {
	case "gemini":
		b.RouteTypeID, b.VendorModelID = "RT-GEMINI-API-GENERATE-CONTENT", "gemini-3.8-flash"
	case "openai":
		b.RouteTypeID, b.VendorModelID = "RT-OPENAI-API-HTTP", "gpt-6-luna"
	case "anthropic":
		b.RouteTypeID, b.VendorModelID = "anthropic-api", "claude-opus-5-5"
	}
	return b
}

// Signature is the opaque value of every part a source attached.
func Signature(source string) string { return "sealed-by-" + source }

// Entry is one finished turn with a tool round as the source left it: Gemini
// signs text, tool calls and images as well as reasoning, OpenAI and Claude
// only reasoning.
func Entry(source string) seam.TranscriptEntry {
	part := func(format string) *seam.ProviderPartState {
		return &seam.ProviderPartState{Format: format, Binding: Binding(source), Signature: Signature(source)}
	}
	text := seam.ContentBlock{Type: seam.ContentBlockText, Text: source + " answer"}
	id := seam.OpaqueID("call_" + source)
	call := seam.ContentBlock{Type: seam.ContentBlockToolUse, ToolCall: &seam.ToolCall{ID: id, IDSource: seam.ToolCallIDProvider,
		Name: "lookup", Arguments: json.RawMessage(`{"q":"` + source + ` query"}`)}}
	var said []seam.ContentBlock
	switch source {
	case "gemini":
		signed := part(seam.GeminiThoughtSignatureV1)
		text.ProviderPart, call.ProviderPart = signed, signed
		image, _ := json.Marshal(map[string]string{"encoding": "base64", "data": ImageData})
		said = []seam.ContentBlock{{Type: seam.ContentBlockReasoning, Text: "gemini thought", ProviderPart: signed}, text,
			{Type: seam.ContentBlockImage, MediaType: "image/png", Size: 4, Data: image, ProviderPart: signed,
				URI: "gormlin-objects://sha256/aa/bb/aabb" + strings.Repeat("0", 60),
				Generated: &seam.GeneratedMedia{Tool: seam.GeneratedToolGeminiInlineData,
					AccountID: "account-gemini", Model: "gemini-3.1-flash-image"}},
			{Type: seam.ContentBlockText, ProviderPart: signed}, call}
	case "openai":
		said = []seam.ContentBlock{{Type: seam.ContentBlockReasoning, Text: "openai thought", ProviderItemID: "rs_openai",
			Data: json.RawMessage(`[{"type":"summary_text","text":"openai thought"}]`), ProviderPart: part(seam.OpenAIEncryptedReasoningV1)}, text, call}
	case "anthropic":
		said = []seam.ContentBlock{{Type: seam.ContentBlockReasoning, Text: "anthropic thought", ProviderPart: part(seam.AnthropicThinkingSignatureV1)},
			{Type: seam.ContentBlockReasoning, ProviderPart: part(seam.AnthropicRedactedThinkingV1)}, text, call}
	}
	last := []seam.ContentBlock{{Type: seam.ContentBlockText, Text: source + " conclusion"}}
	if source == "gemini" {
		// The streaming tail: an empty part that only carries the signature.
		last = append(last, seam.ContentBlock{Type: seam.ContentBlockText, ProviderPart: part(seam.GeminiThoughtSignatureV1)})
	}
	result := seam.ContentBlock{Type: seam.ContentBlockToolResult, ToolResult: &seam.ToolResult{ToolCallID: id, Content: seam.TextContent(source + " tool result")}}
	return seam.TranscriptEntry{WorkingTurns: &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{
		{Role: seam.WorkingTurnUser, Content: seam.TextContent(source + " question")},
		{Role: seam.WorkingTurnAssistant, Content: seam.Content{Blocks: said}},
		{Role: seam.WorkingTurnUser, Content: seam.Content{Blocks: []seam.ContentBlock{result}}},
		{Role: seam.WorkingTurnAssistant, Content: seam.Content{Blocks: last}},
	}}}
}

// Request continues a chat that ran on sources, in order, with a new user
// message on binding, whose model takes images.
func Request(binding seam.BindingCoordinate, sources ...string) seam.DispatchRequest {
	req := seam.DispatchRequest{Binding: binding, Command: seam.SendCommand{ModelBindingID: binding.ModelBindingID,
		ExecutionMode: binding.ExecutionMode, Input: seam.TextContent("the new message")},
		RouteModel: &seam.RouteModelCoordinate{Capabilities: &seam.ModelCapabilities{InputModalities: []string{"text", "image"}}}}
	for _, source := range sources {
		req.History.Entries = append(req.History.Entries, Entry(source))
	}
	return req
}

// CheckForeign fails when wire lost plain content of a source or carries its
// signature or any part format name.
func CheckForeign(t *testing.T, wire string, sources ...string) {
	t.Helper()
	want, never := []string{"the new message"}, formats
	for _, source := range sources {
		want = append(want, source+" question", source+" answer", source+" query", source+" tool result", source+" conclusion")
		never = append(never[:len(never):len(never)], Signature(source))
	}
	for _, text := range want {
		if !strings.Contains(wire, text) {
			t.Errorf("request lost %q: %s", text, wire)
		}
	}
	for _, text := range never {
		if strings.Contains(wire, text) {
			t.Errorf("request carries another provider's %q: %s", text, wire)
		}
	}
}
