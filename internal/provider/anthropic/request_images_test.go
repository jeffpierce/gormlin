package anthropic

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const testImageData = `{"encoding":"base64","data":"aGVsbG8="}`

func TestBuildAPIRequestPreservesOrderedImageBlocks(t *testing.T) {
	body, err := testBuildAPIRequestFromContent("claude-test", 128, seam.Content{Blocks: []seam.ContentBlock{
		{Type: seam.ContentBlockText, Text: "before"},
		{Type: seam.ContentBlockImage, MediaType: "image/png", Data: json.RawMessage(testImageData)},
		{Type: seam.ContentBlockText, Text: "after"},
	}}, nil, nil, false)
	if err != nil {
		t.Fatalf("BuildAPIRequestFromContent: %v", err)
	}
	var wire struct {
		Messages []struct {
			Content []struct {
				Type   string          `json:"type"`
				Text   string          `json:"text"`
				Source json.RawMessage `json:"source"`
			} `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &wire); err != nil {
		t.Fatalf("decode request: %v", err)
	}
	if got := len(wire.Messages[0].Content); got != 3 {
		t.Fatalf("content block count = %d, want 3", got)
	}
	if got := wire.Messages[0].Content[1].Type; got != "image" {
		t.Fatalf("middle block type = %q, want image", got)
	}
	var source struct {
		Type      string `json:"type"`
		MediaType string `json:"media_type"`
		Data      string `json:"data"`
	}
	if err := json.Unmarshal(wire.Messages[0].Content[1].Source, &source); err != nil {
		t.Fatalf("decode image source: %v", err)
	}
	if source.Type != "base64" || source.MediaType != "image/png" || source.Data != "aGVsbG8=" {
		t.Fatalf("unexpected image source: %+v", source)
	}
}

func TestBuildAPIRequestPreservesNestedToolResultImageOrder(t *testing.T) {
	body, err := testBuildAPIRequestFromContent("claude-test", 128, seam.Content{Blocks: []seam.ContentBlock{{
		Type: seam.ContentBlockToolResult,
		ToolResult: &seam.ToolResult{ToolCallID: "call-1", Content: seam.Content{Blocks: []seam.ContentBlock{
			{Type: seam.ContentBlockText, Text: "before"},
			{Type: seam.ContentBlockImage, MediaType: "image/jpeg", Data: json.RawMessage(testImageData)},
			{Type: seam.ContentBlockText, Text: "after"},
		}}},
	}}}, nil, nil, false)
	if err != nil {
		t.Fatalf("BuildAPIRequestFromContent: %v", err)
	}
	var wire struct {
		Messages []struct {
			Content []struct {
				Type      string          `json:"type"`
				ToolUseID string          `json:"tool_use_id"`
				Content   json.RawMessage `json:"content"`
			} `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &wire); err != nil {
		t.Fatalf("decode request: %v", err)
	}
	if len(wire.Messages) != 1 || len(wire.Messages[0].Content) != 1 {
		t.Fatalf("unexpected tool result message shape: %+v", wire.Messages)
	}
	result := wire.Messages[0].Content[0]
	if result.Type != "tool_result" || result.ToolUseID != "call-1" {
		t.Fatalf("unexpected tool result header: %+v", result)
	}
	var blocks []struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(result.Content, &blocks); err != nil {
		t.Fatalf("decode nested content: %v", err)
	}
	if len(blocks) != 3 || blocks[0].Type != "text" || blocks[1].Type != "image" || blocks[2].Type != "text" {
		t.Fatalf("nested content order = %+v", blocks)
	}
}

func TestBuildAPIRequestRejectsUnhydratedOrInvalidImages(t *testing.T) {
	cases := []seam.ContentBlock{
		{Type: seam.ContentBlockImage, MediaType: "image/png", URI: "gormlin-artifacts://image-1"},
		{Type: seam.ContentBlockImage, MediaType: "image/svg+xml", Data: json.RawMessage(testImageData)},
		{Type: seam.ContentBlockImage, MediaType: "image/png", Data: json.RawMessage(`{"encoding":"hex","data":"00"}`)},
		{Type: seam.ContentBlockImage, MediaType: "image/png", Data: json.RawMessage(`{"encoding":"base64","data":"%%%"}`)},
	}
	for i, block := range cases {
		_, err := testBuildAPIRequestFromContent("claude-test", 128, seam.Content{Blocks: []seam.ContentBlock{block}}, nil, nil, false)
		if err == nil {
			t.Errorf("case %d accepted invalid image", i)
		}
	}
	tooLarge := `{"encoding":"base64","data":"` + strings.Repeat("A", ((maxAnthropicImageBytes+3)/3)*4) + `"}`
	_, err := testBuildAPIRequestFromContent("claude-test", 128, seam.Content{Blocks: []seam.ContentBlock{{
		Type: seam.ContentBlockImage, MediaType: "image/webp", Data: json.RawMessage(tooLarge),
	}}}, nil, nil, false)
	if err == nil {
		t.Fatal("accepted oversized image")
	}
}
