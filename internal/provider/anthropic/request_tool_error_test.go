package anthropic

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Guards the 2026-11-09 failure: an error tool result that carried a screenshot
// made Anthropic reject the request (HTTP 400 on messages) on every later send.
func TestErrorToolResultIsSentAsTextOnly(t *testing.T) {
	body, err := testBuildAPIRequestFromContent("claude-test", 128, seam.Content{Blocks: []seam.ContentBlock{{
		Type: seam.ContentBlockToolResult,
		ToolResult: &seam.ToolResult{ToolCallID: "call-1", IsError: true, Content: seam.Content{Blocks: []seam.ContentBlock{
			{Type: seam.ContentBlockText, Text: "scroll_delta_out_of_range"},
			{Type: seam.ContentBlockImage, MediaType: "image/png", Data: json.RawMessage(testImageData)},
		}}},
	}}}, nil, nil, false)
	if err != nil {
		t.Fatalf("BuildAPIRequestFromContent: %v", err)
	}
	var wire struct {
		Messages []struct {
			Content []struct {
				IsError bool `json:"is_error"`
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &wire); err != nil {
		t.Fatalf("decode request: %v", err)
	}
	result := wire.Messages[0].Content[0]
	if !result.IsError || len(result.Content) != 2 {
		t.Fatalf("unexpected error result shape: %+v", result)
	}
	for i, block := range result.Content {
		if block.Type != "text" {
			t.Fatalf("error result block %d is %q, want text only", i, block.Type)
		}
	}
	if result.Content[1].Text != errorResultImageNote || strings.Contains(string(body), `"type":"image"`) {
		t.Fatalf("image was not replaced by the note: %+v", result.Content)
	}
}
