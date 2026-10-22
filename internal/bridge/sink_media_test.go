package bridge

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The page's frame projection reads a generated image from the flat
// content.delta: its object reference and provenance ride beside the text.
func TestPageStreamViewCarriesGeneratedImage(t *testing.T) {
	item := "ig_1"
	block := seam.ContentBlock{Type: seam.ContentBlockImage, ProviderItemID: item, MediaType: "image/png", Size: 143,
		URI: "gormlin-objects://sha256/16/6a/166af6bda1160c9243a85617199f568dfbf601c1eb3096df61e139416b7b15de", Filename: "generated-166af6bda116.png",
		Generated: &seam.GeneratedMedia{Tool: seam.GeneratedToolOpenAIImageGeneration, Model: "gpt-6-luna", Generator: "gpt-image-2",
			RevisedPrompt: "A small gradient tile", Width: 64, Height: 48, Quality: "medium"}}
	view := pageStreamView(seam.StreamEvent{EventType: seam.StreamContentDelta, ProviderItemID: &item,
		Delta: &seam.Content{Blocks: []seam.ContentBlock{block}}})
	raw, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	var page struct {
		Delta struct {
			Text   string `json:"text"`
			Images []struct {
				URI       string               `json:"uri"`
				MediaType string               `json:"media_type"`
				Size      int64                `json:"size"`
				Generated *seam.GeneratedMedia `json:"generated"`
			} `json:"images"`
		} `json:"delta"`
	}
	if err := json.Unmarshal(raw, &page); err != nil || len(page.Delta.Images) != 1 || page.Delta.Images[0].URI != block.URI ||
		page.Delta.Images[0].Generated == nil || page.Delta.Images[0].Generated.Generator != "gpt-image-2" || strings.Contains(string(raw), `"data"`) {
		t.Fatalf("flat page delta lost the generated image: %s", raw)
	}
	t.Logf("page delta: %s", raw)
}
