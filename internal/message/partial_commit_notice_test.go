package message

import (
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRetainedStoppedContentPreservesStructuredContentWithoutHostProse(t *testing.T) {
	binding := seam.BindingCoordinate{AccountID: "account", RouteInstanceID: "route",
		RouteTypeID: "anthropic", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary}
	blocks := []seam.ContentBlock{
		{Type: seam.ContentBlockText, Text: "guesses,"},
		{Type: seam.ContentBlockReasoning, Text: "retained reasoning", ProviderPart: &seam.ProviderPartState{
			Format: seam.AnthropicThinkingSignatureV1, Binding: binding, Signature: "opaque-signed-state"}},
		{Type: seam.ContentBlockToolUse, ToolCall: &seam.ToolCall{ID: "tool-1", Name: "lookup", Arguments: []byte(`{"q":"x"}`)}},
		{Type: seam.ContentBlockToolResult, ToolResult: &seam.ToolResult{ToolCallID: "tool-1", Content: seam.TextContent("observed result")}},
	}
	content := retainedPartial(blocks, nil, seam.TypedError{Code: seam.CodeCancelled})
	if len(content.Blocks) != len(blocks) {
		t.Fatalf("retained block count = %d, want original %d", len(content.Blocks), len(blocks))
	}
	if !reflect.DeepEqual(content.Blocks[:len(blocks)], blocks) {
		t.Fatal("partial settlement changed original text, reasoning, signature or tool blocks")
	}
}
