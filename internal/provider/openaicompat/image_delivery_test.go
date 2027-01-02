package openaicompat

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider/compatdialect"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// gormlin_bugs:261 through the real compat adapter: a vision model's fs read
// of a PNG reaches the host as an image_url part in the user message after
// the tool message; a model with no vision fact gets the text reference.
func TestCompatToolImageReachesHostAfterToolMessage(t *testing.T) {
	h := newHost(t, func(w http.ResponseWriter, r *http.Request) {
		sse(w, `data: {"id":"c","choices":[{"index":0,"delta":{"role":"assistant","content":"seen"}}]}`,
			`data: {"id":"c","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`, `data: [DONE]`)
	})
	a, logs := newAdapter(t, h, compatdialect.KindCustom, "Mock", "vision-model", compatdialect.Dialect{}, false)
	call := seam.ToolCall{ID: "call_read", Name: "fs", Arguments: json.RawMessage(`{"action":"read"}`)}
	result := seam.ToolResult{ToolCallID: call.ID, Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockImage,
		MediaType: "image/png", Size: 4, Data: json.RawMessage(`{"encoding":"base64","data":"cG5nIQ=="}`)}}}}
	response := seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolUse, ToolCall: &call},
		{Type: seam.ContentBlockToolResult, ToolResult: &result}}}
	req := seam.DispatchRequest{Binding: a.binding, Credential: testCredential{},
		RouteModel: &seam.RouteModelCoordinate{Capabilities: &seam.ModelCapabilities{InputModalities: []string{"text", "image"}}},
		History:    seam.Transcript{Entries: []seam.TranscriptEntry{{Input: seam.TextContent("read it"), Response: &response}}},
		Command:    seam.SendCommand{ModelBindingID: a.binding.ModelBindingID, Stream: true, Input: seam.TextContent("what is it")}}
	if !a.SupportsImageInputFor(req) || a.SupportsImageInput() || !a.DeliversToolResultImagesFor(req) {
		t.Fatal("a listed vision model is not offered images, or the route claims images for every model")
	}
	if _, err := a.Dispatch(context.Background(), req, &recordingSink{}); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(h.requests[0].body["messages"])
	var messages []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	}
	_ = json.Unmarshal(raw, &messages)
	shapes := make([]string, len(messages))
	for i, m := range messages {
		shapes[i] = m.Role
		if strings.HasPrefix(string(m.Content), "[") {
			shapes[i] += ":parts"
		}
	}
	// An ordinary turn without a definition now leads with the operating prompt.
	if strings.Join(shapes, " ") != "system user assistant tool user:parts user" || !strings.Contains(string(messages[4].Content), `"image_url":{"url":"data:image/png;base64,cG5nIQ=="}`) {
		t.Fatalf("messages = %v", shapes)
	}
	mustContain(t, logs.String(), "chat completions tool-result images sent", "delivery=user_image_parts", "image_count=1",
		"module=provider.openaicompat", "tool_call_ids=[call_read]")

	req.RouteModel = nil
	if a.SupportsImageInputFor(req) || a.DeliversToolResultImagesFor(req) {
		t.Fatal("a model with no vision fact is offered images")
	}
	mustContain(t, logs.String(), "tool-result images not sent to this model", "cause=model_vision_unreported")
}
