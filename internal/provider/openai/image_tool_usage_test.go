package openai

import (
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The image tool's token counts in a terminal response become usage facts, so
// pricing can price the image from them. The shape is tool_usage.image_gen as
// the Responses API reference documents it (read 2026-11-10).
func TestImageToolUsageBecomesUsageFacts(t *testing.T) {
	var response responsesWire
	terminal := `{"status":"completed","tool_usage":{"image_gen":{"input_tokens":420,
		"input_tokens_details":{"image_tokens":20,"text_tokens":400},
		"cached_tokens_details":{"cached_image_tokens":0,"cached_text_tokens":100},
		"output_tokens":2000,"output_tokens_details":{"image_tokens":2000,"text_tokens":0}},"web_search":{"num_requests":0}}}`
	if err := json.Unmarshal([]byte(terminal), &response); err != nil || response.ToolUsage == nil {
		t.Fatalf("tool_usage not decoded: %v", err)
	}
	images := newResponsesImages(seam.DispatchRequest{})
	images.toolUsage(response.ToolUsage.ImageGen)
	var facts map[string]int64
	if err := json.Unmarshal(images.usageFacts(nil).Facts, &facts); err != nil {
		t.Fatal(err)
	}
	prefix := "image_generation_tool_tokens:" + ImageGenerationModel + ":"
	want := map[string]int64{prefix + "text_input": 400, prefix + "image_input": 20, prefix + "cached_text_input": 100, prefix + "image_output": 2000}
	if len(facts) != len(want) {
		t.Fatalf("facts = %v", facts)
	}
	for key, value := range want {
		if facts[key] != value {
			t.Fatalf("%s = %d, want %d (facts %v)", key, facts[key], value, facts)
		}
	}

	// Output details can be omitted: the output count is the image tokens.
	bare := newResponsesImages(seam.DispatchRequest{})
	output := int64(1500)
	bare.toolUsage(&responsesImageGenUsage{OutputTokens: &output})
	if err := json.Unmarshal(bare.usageFacts(nil).Facts, &facts); err != nil || facts[prefix+"image_output"] != 1500 {
		t.Fatalf("facts = %v, err %v", facts, err)
	}
}
