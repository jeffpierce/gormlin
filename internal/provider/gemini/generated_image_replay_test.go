package gemini

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Jeff, 2026-12-01 13:44 ("Go with A"): an image gpt-6.2-sol generated earlier
// reaches a Gemini model whose recorded capabilities take images as
// user-role inlineData, never between a functionCall and its response, and
// is the model-turn note when the model takes no images or support is unknown.
func buildWithForeignImage(t *testing.T, modalities []string) (wireRequest, *requestPlan) {
	return buildForeignImageRequest(t, modalities, true)
}

func buildForeignImageRequest(t *testing.T, modalities []string, answered bool) (wireRequest, *requestPlan) {
	t.Helper()
	hydrated, _ := json.Marshal(map[string]string{"encoding": "base64", "data": base64.StdEncoding.EncodeToString([]byte("png!"))})
	image := seam.ContentBlock{Type: seam.ContentBlockImage, MediaType: "image/png", Size: 4, Data: hydrated,
		URI: "gormlin-objects://sha256/aa/bb/aabb" + strings.Repeat("0", 60), ProviderItemID: "ig_1",
		Generated: &seam.GeneratedMedia{Tool: seam.GeneratedToolOpenAIImageGeneration, AccountID: "acct-openai", Model: "gpt-6.2-sol"}}
	call := seam.ContentBlock{Type: seam.ContentBlockToolUse, ToolCall: &seam.ToolCall{ID: "call_1", Name: "look", Arguments: json.RawMessage(`{}`)}}
	result := seam.ContentBlock{Type: seam.ContentBlockToolResult, ToolResult: &seam.ToolResult{ToolCallID: "call_1", Content: seam.TextContent("seen")}}
	binding := testBinding()
	binding.VendorModelID = "gemini-3.8-flash"
	req := seam.DispatchRequest{Binding: binding, Command: seam.SendCommand{ModelBindingID: binding.ModelBindingID, Input: seam.TextContent("what is in it?")},
		WorkingTurns: &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{
			{Sequence: 0, Role: seam.WorkingTurnUser, Content: seam.TextContent("draw a cat")},
			{Sequence: 1, Role: seam.WorkingTurnAssistant, Content: seam.Content{Blocks: []seam.ContentBlock{image, call}}},
			{Sequence: 2, Role: seam.WorkingTurnUser, Content: seam.Content{Blocks: []seam.ContentBlock{result}}}}}}
	if !answered {
		req.WorkingTurns.Turns[2].Content = seam.TextContent("what is in it?")
	}
	if modalities != nil {
		req.RouteModel = &seam.RouteModelCoordinate{Capabilities: &seam.ModelCapabilities{InputModalities: modalities}}
	}
	raw, plan, err := buildRequest(req, nil)
	if err != nil {
		t.Fatal(err)
	}
	var wire wireRequest
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	return wire, plan
}

func TestEarlierOpenAIImageReachesGeminiAsUserInlineData(t *testing.T) {
	if !(&Adapter{}).DeliversAssistantImage(seam.DispatchRequest{Binding: testBinding(), RouteModel: &seam.RouteModelCoordinate{
		Capabilities: &seam.ModelCapabilities{InputModalities: []string{"text", "image"}}}},
		seam.ContentBlock{Type: seam.ContentBlockImage, URI: "x", Generated: &seam.GeneratedMedia{Model: "gpt-6.2-sol"}}) {
		t.Fatal("host would not read a foreign image for an image-input model")
	}
	wire, plan := buildWithForeignImage(t, []string{"text", "image"})
	raw, _ := json.Marshal(wire.Contents)
	imageAt, responseAt := -1, -1
	for i, content := range wire.Contents {
		for _, part := range content.Parts {
			if len(part.InlineData) > 0 {
				imageAt = i
				if content.Role != "user" || !strings.Contains(string(part.InlineData), base64.StdEncoding.EncodeToString([]byte("png!"))) {
					t.Fatalf("image not user-role inlineData: %s", raw)
				}
			}
			if part.FunctionResponse != nil {
				responseAt = i
			}
		}
	}
	if imageAt < 0 || responseAt < 0 || imageAt <= responseAt || !strings.Contains(string(raw), "by gpt-6.2-sol") ||
		strings.Contains(string(raw), "It is not re-sent") || plan.generated.InputImages != 1 {
		t.Fatalf("image at %d, function response at %d, tally %+v: %s", imageAt, responseAt, plan.generated, raw)
	}
}

// imggate review 3: an image held behind a functionCall that never got its
// response is the note (call_without_result), never dropped and counted sent.
func TestGeminiHeldImageBehindUnansweredCallIsTheNote(t *testing.T) {
	wire, plan := buildForeignImageRequest(t, []string{"text", "image"}, false)
	raw, _ := json.Marshal(wire.Contents)
	g := plan.generated
	if strings.Contains(string(raw), "inlineData") || !strings.Contains(string(raw), "It is not re-sent") ||
		g.InputImages != 0 || g.Notes != 1 || g.Reasons["call_without_result"] != 1 || plan.media.userParts != 0 {
		t.Fatalf("tally %+v media %+v: %s", g, plan.media, raw)
	}
}

func TestEarlierOpenAIImageIsGeminiNoteWithoutRecordedImageInput(t *testing.T) {
	for reason, modalities := range map[string][]string{"model_no_image_input": {"text"}, "capability_unknown": nil} {
		wire, plan := buildWithForeignImage(t, modalities)
		raw, _ := json.Marshal(wire.Contents)
		if strings.Contains(string(raw), "inlineData") || !strings.Contains(string(raw), "[Gormlin: an image generated earlier") ||
			plan.generated.Notes != 1 || plan.generated.Reasons[reason] != 1 {
			t.Fatalf("%s: want the note, got %+v: %s", reason, plan.generated, raw)
		}
	}
}
