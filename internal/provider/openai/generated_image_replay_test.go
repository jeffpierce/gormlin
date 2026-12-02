package openai

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Jeff, 2026-12-01 13:44 ("Go with A"): an earlier generated image goes to
// any model whose recorded capabilities take images, whatever model or
// provider made it. Here gpt-6.2-sol and a Gemini model made the images and
// gpt-6-luna (Responses) or gpt-4.1 (Chat Completions) receives them.
func foreignGeneratedImage(model, tool string, account seam.OpaqueID) seam.ContentBlock {
	hydrated, _ := json.Marshal(map[string]string{"encoding": "base64", "data": base64.StdEncoding.EncodeToString([]byte("png!"))})
	return seam.ContentBlock{Type: seam.ContentBlockImage, MediaType: "image/png", Size: 4, Data: hydrated,
		URI:       "gormlin-objects://sha256/aa/bb/aabb" + strings.Repeat("0", 60),
		Generated: &seam.GeneratedMedia{Tool: tool, AccountID: account, Model: model, RevisedPrompt: "a cat"}}
}

func encodeWithHistoryImage(t *testing.T, model string, modalities []string, image seam.ContentBlock) (string, reasoningReplay, seam.DispatchRequest) {
	t.Helper()
	binding := imageBinding()
	binding.VendorModelID = model
	req := seam.DispatchRequest{Binding: binding, Command: seam.SendCommand{Input: seam.TextContent("what is in the picture?")},
		History: seam.Transcript{Entries: []seam.TranscriptEntry{{Input: seam.TextContent("draw a cat"),
			Response: &seam.Content{Blocks: []seam.ContentBlock{image, {Type: seam.ContentBlockText, Text: "Here."}}}}}}}
	if modalities != nil {
		req.RouteModel = &seam.RouteModelCoordinate{Capabilities: &seam.ModelCapabilities{InputModalities: modalities}}
	}
	raw, replay, err := encodeRequest(req, nil)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw), replay, req
}

func TestEarlierGeneratedImageFromAnotherModelReachesAnImageModel(t *testing.T) {
	for _, image := range []seam.ContentBlock{
		foreignGeneratedImage("gpt-6.2-sol", seam.GeneratedToolOpenAIImageGeneration, "account"),
		foreignGeneratedImage("gemini-3.1-flash-image", seam.GeneratedToolGeminiInlineData, "acct-gemini"),
	} {
		for _, model := range []string{"gpt-6-luna", "gpt-4.1"} {
			if !(&Adapter{}).DeliversAssistantImage(seam.DispatchRequest{RouteModel: &seam.RouteModelCoordinate{
				Capabilities: &seam.ModelCapabilities{InputModalities: []string{"text", "image"}}}}, image) {
				t.Fatalf("host would not read the %s image for %s", image.Generated.Model, model)
			}
			raw, replay, req := encodeWithHistoryImage(t, model, []string{"text", "image"}, image)
			if !strings.Contains(raw, `"role":"user"`) || !strings.Contains(raw, "data:image/png;base64,cG5nIQ==") ||
				!strings.Contains(raw, "generated earlier in this conversation by the assistant (by "+image.Generated.Model) ||
				strings.Contains(raw, "It is not re-sent") || strings.Contains(raw, "image_generation_call") {
				t.Fatalf("%s made it, %s receives: no user-side image in %s", image.Generated.Model, model, raw)
			}
			var log bytes.Buffer
			(&Adapter{log: slog.New(slog.NewTextHandler(&log, nil))}).logImageReplay(context.Background(), req, replay)
			for _, want := range []string{"history carried earlier generated images", "receiving_model=" + model,
				`made_by_models="` + image.Generated.Model + `=1"`, "replayed_as_input_image=1", "sent_as_text_note=0"} {
				if !strings.Contains(log.String(), want) {
					t.Fatalf("log missing %q: %s", want, log.String())
				}
			}
		}
	}
}

func TestEarlierGeneratedImageIsTheNoteWithoutRecordedImageInput(t *testing.T) {
	image := foreignGeneratedImage("gpt-6.2-sol", seam.GeneratedToolOpenAIImageGeneration, "account")
	failed := image
	failed.URI, failed.Data = "", nil
	failed.Generated = &seam.GeneratedMedia{Model: "gpt-6.2-sol", Failure: &seam.GeneratedMediaFailure{Code: "moderation_blocked", Message: "Blocked."}}
	for _, c := range []struct {
		modalities []string
		image      seam.ContentBlock
		reason     string
	}{{[]string{"text"}, image, "model_no_image_input"}, {nil, image, "capability_unknown"},
		{[]string{"text", "image"}, failed, "failure_image"}} {
		raw, replay, req := encodeWithHistoryImage(t, "gpt-6-luna", c.modalities, c.image)
		if strings.Contains(raw, "input_image") || strings.Contains(raw, "cG5nIQ==") || !strings.Contains(raw, "[Gormlin: ") {
			t.Fatalf("%s: image sent where the note must go: %s", c.reason, raw)
		}
		var log bytes.Buffer
		(&Adapter{log: slog.New(slog.NewTextHandler(&log, nil))}).logImageReplay(context.Background(), req, replay)
		if !strings.Contains(log.String(), "sent_as_text_note=1") || !strings.Contains(log.String(), `reasons="`+c.reason+`=1"`) {
			t.Fatalf("%s: log does not name the note's reason: %s", c.reason, log.String())
		}
	}
}
