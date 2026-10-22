package provider

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestMCPTextSupplementDoesNotRepeatUnframedJSON(t *testing.T) {
	frame := "SECURITY FRAME source=\"mcp.lookup\"\nBEGIN UNTRUSTED CONTENT [frame=abc]\n{\"message\":\"payload\"}\nEND UNTRUSTED CONTENT [frame=abc]"
	result := seam.ToolResult{
		Content:           seam.TextContent(frame),
		StructuredContent: []byte(`{"message":"payload"}`),
		Metadata:          []byte(`{"source":"mcp","untrusted_data":true,"remote_meta":{"value":"payload"}}`),
	}
	text := ToolResultText(result)
	if !strings.Contains(text, "BEGIN UNTRUSTED CONTENT [frame=abc]") {
		t.Fatalf("model-facing frame was lost: %s", text)
	}
	if strings.Count(text, "payload") != 1 {
		t.Fatalf("MCP JSON was repeated outside the frame: %s", text)
	}
}
