package gemini

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// An earlier image Gemini cannot take back (here OpenAI's) is the shared note
// in the model turn. On a Gemini 3 image model, which validates model-part
// signatures strictly, that Gormlin-written note carries Google's documented
// validator bypass; on Gemini 2.5 Flash Image it carries none. The host reads
// no bytes for it (DeliversAssistantImage is false).
func TestForeignImageNoteSignedOnlyForStrictImageModels(t *testing.T) {
	foreign := seam.ContentBlock{Type: seam.ContentBlockImage, URI: "gormlin-objects://sha256/aa/bb/aabb" + strings.Repeat("0", 60), Size: 9,
		MediaType: "image/png", ProviderItemID: "ig_1", Generated: &seam.GeneratedMedia{Tool: seam.GeneratedToolOpenAIImageGeneration,
			AccountID: "acct-openai", Model: "gpt-6-luna", Generator: "gpt-image-2", RevisedPrompt: "a red kite"}}
	for model, wantSignature := range map[string]string{"gemini-3.1-flash-image": validatorBypassSignature, "gemini-2.5-flash-image": "", "gemini-3.8-flash": ""} {
		binding := testBinding()
		binding.VendorModelID = model
		req := seam.DispatchRequest{Binding: binding, Command: seam.SendCommand{ModelBindingID: binding.ModelBindingID, Input: seam.TextContent("make it orange")},
			History: seam.Transcript{Entries: []seam.TranscriptEntry{{Input: seam.TextContent("draw a kite"),
				Response: &seam.Content{Blocks: []seam.ContentBlock{foreign}}}}}}
		if (&Adapter{}).DeliversAssistantImage(req, foreign) {
			t.Fatalf("%s: a foreign image must not be hydrated", model)
		}
		raw, err := encodeRequest(req, nil)
		if err != nil {
			t.Fatal(err)
		}
		var wire wireRequest
		if err := json.Unmarshal(raw, &wire); err != nil {
			t.Fatal(err)
		}
		found := false
		for _, content := range wire.Contents {
			for _, part := range content.Parts {
				if content.Role == "model" && strings.Contains(part.Text, "[Gormlin: an image generated earlier") {
					found = part.ThoughtSignature == wantSignature && len(part.InlineData) == 0
				}
			}
		}
		if !found {
			t.Fatalf("%s: model-turn note with signature %q missing: %s", model, wantSignature, raw)
		}
	}
}
