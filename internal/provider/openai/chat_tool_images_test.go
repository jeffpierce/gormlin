package openai

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// gormlin_bugs:261: on Chat Completions an fs read of a PNG reached the model
// only as "[image attachment was not attached as media to this model; ...]".
// Ruling gormlin:189: the image goes in one user message after the tool
// messages, labelled with the tool call it came from.
func chatImageRequest(model, mediaType string) seam.DispatchRequest {
	call := seam.ToolCall{ID: "call_read", Name: "fs", Arguments: json.RawMessage(`{"action":"read","path":"a.png"}`)}
	image := seam.ContentBlock{Type: seam.ContentBlockImage, MediaType: mediaType, Size: 4,
		URI: "gormlin-objects://sha256/ab/cd/abcd", Data: json.RawMessage(`{"encoding":"base64","data":"cG5nIQ=="}`)}
	result := seam.ToolResult{ToolCallID: call.ID, Content: seam.Content{Blocks: []seam.ContentBlock{
		{Type: seam.ContentBlockText, Text: "read a.png"}, image}}}
	response := seam.Content{Blocks: []seam.ContentBlock{
		{Type: seam.ContentBlockToolUse, ToolCall: &call}, {Type: seam.ContentBlockToolResult, ToolResult: &result}}}
	req := seam.DispatchRequest{Binding: seam.BindingCoordinate{VendorModelID: model, RouteTypeID: "RT-OPENAI-COMPAT-HTTP"},
		History: seam.Transcript{Entries: []seam.TranscriptEntry{{Input: seam.TextContent("read the picture"), Response: &response}}}}
	req.Command.Input = seam.TextContent("what do you see")
	return req
}

type chatWireMessage struct {
	Role       string          `json:"role"`
	ToolCallID string          `json:"tool_call_id"`
	Content    json.RawMessage `json:"content"`
}

func chatBodyMessages(t *testing.T, raw []byte) []chatWireMessage {
	t.Helper()
	var body struct {
		Messages []chatWireMessage `json:"messages"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	return body.Messages
}

func TestChatCompletionsToolImageGoesInUserMessageAfterToolMessages(t *testing.T) {
	req := chatImageRequest("witness-model", "image/png")
	var logs bytes.Buffer
	raw, err := EncodeChatRequest(req, nil, ChatRequestOptions{Compat: true, Log: slog.New(slog.NewJSONHandler(&logs, nil))})
	if err != nil {
		t.Fatal(err)
	}
	messages := chatBodyMessages(t, raw)
	roles := make([]string, len(messages))
	for i, m := range messages {
		roles[i] = m.Role
	}
	if strings.Join(roles, ",") != "user,assistant,tool,user,user" {
		t.Fatalf("roles = %v", roles)
	}
	var toolText string
	if err := json.Unmarshal(messages[2].Content, &toolText); err != nil || messages[2].ToolCallID != "call_read" ||
		!strings.Contains(toolText, "read a.png") || !strings.Contains(toolText, "attached in the user message after the tool results") ||
		strings.Contains(toolText, "was not attached as media") {
		t.Fatalf("tool message = %s (%v)", messages[2].Content, err)
	}
	var parts []struct {
		Type     string            `json:"type"`
		Text     string            `json:"text"`
		ImageURL map[string]string `json:"image_url"`
	}
	if err := json.Unmarshal(messages[3].Content, &parts); err != nil {
		t.Fatalf("image message content = %s", messages[3].Content)
	}
	if len(parts) != 2 || parts[0].Type != "text" || parts[0].Text != "Image 1 of 1 returned by tool call call_read (fs):" ||
		parts[1].Type != "image_url" || parts[1].ImageURL["url"] != "data:image/png;base64,cG5nIQ==" {
		t.Fatalf("image message parts = %+v", parts)
	}
	var line map[string]any
	if err := json.Unmarshal(logs.Bytes(), &line); err != nil || line["msg"] != "chat completions tool-result images sent" ||
		line["delivery"] != "user_image_parts" || line["image_count"] != float64(1) || line["bytes"] != float64(4) ||
		line["model"] != "witness-model" || line["route"] != "RT-OPENAI-COMPAT-HTTP" {
		t.Fatalf("log = %s", logs.String())
	}
	// The OpenAI adapter's own Chat Completions models are offered the images.
	if !(&Adapter{}).DeliversToolResultImagesFor(chatImageRequest("gpt-4.1", "image/png")) {
		t.Fatal("a Chat Completions model is not offered tool-result images")
	}
}

func TestChatCompletionsUserImageIsLogged(t *testing.T) {
	req := seam.DispatchRequest{Binding: seam.BindingCoordinate{VendorModelID: "witness-model", RouteTypeID: "RT-OPENAI-COMPAT-HTTP"}}
	req.Command.Input = seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "look"},
		{Type: seam.ContentBlockImage, MediaType: "image/png", Size: 4, Data: json.RawMessage(`{"encoding":"base64","data":"cG5nIQ=="}`)}}}
	var logs bytes.Buffer
	raw, err := EncodeChatRequest(req, nil, ChatRequestOptions{Compat: true, Log: slog.New(slog.NewJSONHandler(&logs, nil))})
	if err != nil {
		t.Fatal(err)
	}
	if messages := chatBodyMessages(t, raw); len(messages) != 1 || !strings.Contains(string(messages[0].Content), `"image_url"`) {
		t.Fatalf("messages = %s", raw)
	}
	if !strings.Contains(logs.String(), `"source":"user_attachment"`) || !strings.Contains(logs.String(), `"bytes":4`) {
		t.Fatalf("log = %s", logs.String())
	}
}

func TestChatCompletionsToolImageWithheldKeepsReference(t *testing.T) {
	req := chatImageRequest("witness-model", "image/bmp")
	var logs bytes.Buffer
	raw, err := EncodeChatRequest(req, nil, ChatRequestOptions{Compat: true, Log: slog.New(slog.NewJSONHandler(&logs, nil))})
	if err != nil {
		t.Fatal(err)
	}
	messages := chatBodyMessages(t, raw)
	if len(messages) != 4 || messages[2].Role != "tool" || !strings.Contains(string(messages[2].Content), "was not attached as media") {
		t.Fatalf("messages = %+v", messages)
	}
	if !strings.Contains(logs.String(), `"cause":"unsupported_mime"`) || !strings.Contains(logs.String(), `"level":"WARN"`) {
		t.Fatalf("log = %s", logs.String())
	}

	// A host model with no vision fact is not offered tool images, and the log says why.
	logs.Reset()
	if DeliversChatToolResultImages(slog.New(slog.NewJSONHandler(&logs, nil)), chatImageRequest("witness-model", "image/png")) ||
		!strings.Contains(logs.String(), `"cause":"model_vision_unreported"`) || !strings.Contains(logs.String(), `"tool_call_ids":["call_read"]`) {
		t.Fatalf("unreported vision delivered or unlogged: %s", logs.String())
	}
	vision := chatImageRequest("witness-model", "image/png")
	vision.RouteModel = &seam.RouteModelCoordinate{Capabilities: &seam.ModelCapabilities{InputModalities: []string{"text", "image"}}}
	if !DeliversChatToolResultImages(nil, vision) {
		t.Fatal("a vision model on a Chat Completions host is not offered tool images")
	}
}
