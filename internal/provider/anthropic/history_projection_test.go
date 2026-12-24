package anthropic

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestTranscriptProjectionPreservesReadableAndValidHistory(t *testing.T) {
	selected := thinkingBinding()
	selected.ModelBindingID = ""
	selected.VendorModelID = "claude-haiku-5-5"
	foreign := selected
	foreign.VendorModelID = "claude-sonnet-5"
	turns := []Turn{{Role: "assistant", Content: seam.Content{Blocks: []seam.ContentBlock{
		{Type: seam.ContentBlockReasoning, Text: "foreign-private-summary", ProviderPart: &seam.ProviderPartState{
			Format: seam.AnthropicThinkingSignatureV1, Binding: foreign, Signature: "foreign-signature"}},
		{Type: seam.ContentBlockReasoning, Text: "cancelled-unsigned-summary"},
		{Type: seam.ContentBlockReasoning, Text: "same-route-summary", ProviderPart: &seam.ProviderPartState{
			Format: seam.AnthropicThinkingSignatureV1, Binding: selected, Signature: "same-route-signature"}},
		{Type: seam.ContentBlockText, Text: "visible assistant answer"},
		{Type: seam.ContentBlockToolUse, ToolCall: &seam.ToolCall{ID: "tool-1", Name: "lookup", Arguments: []byte(`{"q":"x"}`)}},
	}}}, {Role: "user", Content: seam.Content{Blocks: []seam.ContentBlock{
		{Type: seam.ContentBlockToolResult, ToolResult: &seam.ToolResult{ToolCallID: "tool-1", Content: seam.TextContent("tool result")}},
		{Type: seam.ContentBlockText, Text: "visible follow-up"},
	}}}}

	projected, stats := ProjectTranscriptHistory(turns, selected)
	if stats.Omitted != 2 || stats.ForeignTarget != 1 || stats.Unsigned != 1 {
		t.Fatalf("projection stats = %+v, want one foreign and one unsigned omission", stats)
	}
	if len(turns[0].Content.Blocks) != 5 || turns[0].Content.Blocks[0].ProviderPart == nil {
		t.Fatal("projection mutated durable transcript input")
	}
	wire, err := testBuildAPIRequest(RequestInput{Model: selected.VendorModelID, Binding: selected, MaxTokens: 512, Messages: projected})
	if err != nil {
		t.Fatalf("projected transcript failed provider translation: %v", err)
	}
	for _, want := range []string{"visible assistant answer", "visible follow-up", "tool-1", "same-route-signature", "tool result"} {
		if !strings.Contains(string(wire), want) {
			t.Errorf("projected wire lost %q: %s", want, wire)
		}
	}
	for _, forbidden := range []string{"foreign-private-summary", "foreign-signature", "cancelled-unsigned-summary"} {
		if strings.Contains(string(wire), forbidden) {
			t.Errorf("projected wire replayed %q", forbidden)
		}
	}
}

func TestProjectTranscriptHistoryDropsUnsupportedProviderParts(t *testing.T) {
	selected := thinkingBinding()
	block := seam.ContentBlock{Type: seam.ContentBlockReasoning, Text: "gemini-private", ProviderPart: &seam.ProviderPartState{
		Format: seam.GeminiThoughtSignatureV1, Binding: selected, Signature: "opaque"}}
	projected, stats := ProjectTranscriptHistory([]Turn{{Role: "assistant", Content: seam.Content{Blocks: []seam.ContentBlock{block}}}}, selected)
	if stats.Omitted != 1 || stats.Unsupported != 1 || len(projected) != 0 {
		t.Fatalf("unsupported provider part projection = turns %d stats %+v", len(projected), stats)
	}
	if _, err := testBuildAPIRequest(RequestInput{Model: selected.VendorModelID, Binding: selected, MaxTokens: 64,
		Messages: []Turn{{Role: "assistant", Content: seam.Content{Blocks: []seam.ContentBlock{block}}}}}); err != nil {
		t.Fatalf("direct request builder refused another provider's reasoning: %v", err)
	}
}
