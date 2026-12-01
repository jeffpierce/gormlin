package anthropic

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Jeff, 2026-12-01 13:44 ("Go with A"): an image gpt-6.2-sol generated
// earlier reaches a Claude model whose recorded capabilities take images as
// a user-side image block, after the tool_result of any call in that turn,
// and is the note when the model takes no images or its support is unknown.
func openAIGeneratedImage() seam.ContentBlock {
	hydrated, _ := json.Marshal(map[string]string{"encoding": "base64", "data": base64.StdEncoding.EncodeToString([]byte("png!"))})
	return seam.ContentBlock{Type: seam.ContentBlockImage, MediaType: "image/png", Size: 4, Data: hydrated,
		URI: "gormlin-objects://sha256/aa/bb/aabb" + strings.Repeat("0", 60), ProviderItemID: "ig_1",
		Generated: &seam.GeneratedMedia{Tool: seam.GeneratedToolOpenAIImageGeneration, AccountID: "acct-openai",
			Model: "gpt-6.2-sol", Width: 1024, Height: 1024}}
}

func buildWithHistoryImage(t *testing.T, modalities []string) (apiRequest, BuildReport) {
	t.Helper()
	call := seam.ContentBlock{Type: seam.ContentBlockToolUse, ToolCall: &seam.ToolCall{ID: "toolu_1", Name: "look", Arguments: json.RawMessage(`{}`)}}
	result := seam.ContentBlock{Type: seam.ContentBlockToolResult, ToolResult: &seam.ToolResult{ToolCallID: "toolu_1",
		Content: seam.TextContent("seen")}}
	var caps *seam.ModelCapabilities
	if modalities != nil {
		caps = &seam.ModelCapabilities{InputModalities: modalities}
	}
	body, report, err := buildAPIRequest(RequestInput{Model: "claude-opus-5-5", MaxTokens: 1024, Capabilities: caps,
		Messages: []Turn{{Role: "user", Content: seam.TextContent("draw a cat")},
			{Role: "assistant", Content: seam.Content{Blocks: []seam.ContentBlock{openAIGeneratedImage(), call}}},
			{Role: "user", Content: seam.Content{Blocks: []seam.ContentBlock{result}}},
			{Role: "user", Content: seam.TextContent("what is in the picture?")}}})
	if err != nil {
		t.Fatal(err)
	}
	return body, report
}

func TestEarlierOpenAIImageReachesClaudeAsUserImage(t *testing.T) {
	body, report := buildWithHistoryImage(t, []string{"text", "image"})
	raw, _ := json.Marshal(body.Messages)
	var after []apiContentBlock
	for i, m := range body.Messages {
		for j, b := range m.Content {
			if b.Type == "image" {
				if m.Role != "user" || b.Source == nil || b.Source.Data != base64.StdEncoding.EncodeToString([]byte("png!")) {
					t.Fatalf("image not a user-side base64 block: %s", raw)
				}
				after = m.Content[:j]
				if i == 0 || body.Messages[i-1].Role != "assistant" {
					t.Fatalf("image is not right after the assistant turn: %s", raw)
				}
			}
		}
	}
	if len(after) < 2 || after[0].Type != "tool_result" || after[len(after)-1].Text == nil ||
		!strings.Contains(*after[len(after)-1].Text, "by gpt-6.2-sol") {
		t.Fatalf("image must follow the tool_result with its attached note: %s", raw)
	}
	if strings.Contains(string(raw), "It is not re-sent") || report.GeneratedImages.InputImages != 1 || report.GeneratedImages.MadeBy["gpt-6.2-sol"] != 1 {
		t.Fatalf("report %+v body %s", report.GeneratedImages, raw)
	}
}

// imggate review 3: an image held behind a tool call that never got its
// result is the note (call_without_result), never dropped and counted sent.
func TestHeldImageBehindUnansweredCallIsTheNote(t *testing.T) {
	call := seam.ContentBlock{Type: seam.ContentBlockToolUse, ToolCall: &seam.ToolCall{ID: "toolu_1", Name: "look", Arguments: json.RawMessage(`{}`)}}
	body, report, err := buildAPIRequest(RequestInput{Model: "claude-opus-5-5", MaxTokens: 1024,
		Capabilities: &seam.ModelCapabilities{InputModalities: []string{"text", "image"}},
		Messages: []Turn{{Role: "user", Content: seam.TextContent("draw a cat")},
			{Role: "assistant", Content: seam.Content{Blocks: []seam.ContentBlock{openAIGeneratedImage(), call}}},
			{Role: "user", Content: seam.TextContent("what is in the picture?")}}})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(body.Messages)
	g := report.GeneratedImages
	if strings.Contains(string(raw), `"type":"image"`) || !strings.Contains(string(raw), "It is not re-sent") ||
		g.InputImages != 0 || g.Notes != 1 || g.Reasons["call_without_result"] != 1 {
		t.Fatalf("report %+v body %s", g, raw)
	}
}

func TestEarlierOpenAIImageIsTheNoteWithoutRecordedImageInput(t *testing.T) {
	for reason, modalities := range map[string][]string{"model_no_image_input": {"text"}, "capability_unknown": nil} {
		body, report := buildWithHistoryImage(t, modalities)
		raw, _ := json.Marshal(body.Messages)
		if strings.Contains(string(raw), `"type":"image"`) || !strings.Contains(string(raw), "[Gormlin: an image generated earlier") ||
			report.GeneratedImages.Notes != 1 || report.GeneratedImages.Reasons[reason] != 1 {
			t.Fatalf("%s: want the note, got report %+v body %s", reason, report.GeneratedImages, raw)
		}
	}
}
