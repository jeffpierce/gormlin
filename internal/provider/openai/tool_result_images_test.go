package openai

import (
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A tool's image reaches a Responses model as an image. On 2026-11-10 a
// computer_use screenshot of Outlook was captured and the model never saw it:
// the result was sent as text ("tool_images_not_delivered": 1 in the log).
func TestToolResultImageGoesAsImagePartOnResponses(t *testing.T) {
	call := seam.ToolCall{ID: "call_shot", Name: "computer_use", Arguments: json.RawMessage(`{"action":"screenshot"}`)}
	image := seam.ContentBlock{Type: seam.ContentBlockImage, MediaType: "image/png", Size: 4,
		Data: json.RawMessage(`{"encoding":"base64","data":"cG5nIQ=="}`)}
	result := seam.ToolResult{ToolCallID: call.ID, Content: seam.Content{Blocks: []seam.ContentBlock{
		{Type: seam.ContentBlockText, Text: "status: captured"}, image}}}
	response := seam.Content{Blocks: []seam.ContentBlock{
		{Type: seam.ContentBlockToolUse, ToolCall: &call}, {Type: seam.ContentBlockToolResult, ToolResult: &result}}}
	req := seam.DispatchRequest{Binding: seam.BindingCoordinate{VendorModelID: "gpt-6-luna"},
		History: seam.Transcript{Entries: []seam.TranscriptEntry{{Input: seam.TextContent("look at the inbox"), Response: &response}}}}
	req.Command.Input = seam.TextContent("what do you see")
	if !(&Adapter{}).DeliversToolResultImagesFor(req) {
		t.Fatal("a Responses model is not offered tool-result images")
	}
	chat, _, err := encodeRequest(req, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := encodeResponsesRequest(chat)
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Input []struct {
			Type   string          `json:"type"`
			CallID string          `json:"call_id"`
			Output json.RawMessage `json:"output"`
		} `json:"input"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	var parts []map[string]string
	for _, item := range body.Input {
		if item.Type == "function_call_output" && item.CallID == "call_shot" {
			if err := json.Unmarshal(item.Output, &parts); err != nil {
				t.Fatalf("the tool output is not an array of parts: %s", item.Output)
			}
		}
	}
	if len(parts) != 2 || parts[0]["type"] != "input_text" || parts[0]["text"] != "status: captured" ||
		parts[1]["type"] != "input_image" || parts[1]["image_url"] != "data:image/png;base64,cG5nIQ==" {
		t.Fatalf("tool output parts = %v", parts)
	}
	if n, bytes := countImages(rawInputItems(t, raw)); n != 1 || bytes != 4 {
		t.Fatalf("the request log would count %d images, %d bytes", n, bytes)
	}

	// Chat Completions tool messages are text only: the authority is told so.
	chatOnly := req
	chatOnly.Binding.VendorModelID = "gpt-4.1"
	if (&Adapter{}).DeliversToolResultImagesFor(chatOnly) {
		t.Fatal("a Chat Completions model is offered tool-result images it cannot be sent")
	}
}

func rawInputItems(t *testing.T, raw []byte) []json.RawMessage {
	t.Helper()
	var body struct {
		Input []json.RawMessage `json:"input"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	return body.Input
}
