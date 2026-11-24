package introspect

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestReadOpenAIEncryptedReasoningWithoutSummaryUsesUnavailablePlaceholder(t *testing.T) {
	turns := []Turn{{Response: &seam.Content{Blocks: []seam.ContentBlock{{
		Type:         seam.ContentBlockReasoning,
		Data:         json.RawMessage(`[{"type":"summary_text","text":""}]`),
		ProviderPart: &seam.ProviderPartState{Format: seam.OpenAIEncryptedReasoningV1, Signature: "never-render-this"},
	}}}}}

	result, err := runRead(context.Background(), turns, "transcript", []int{1}, "")
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	readText := string(body)
	if !strings.Contains(readText, "encrypted reasoning recorded; provider supplied no readable summary") {
		t.Fatalf("missing factual placeholder: %s", readText)
	}
	if strings.Contains(readText, "never-render-this") {
		t.Fatalf("opaque continuation was exposed: %s", readText)
	}
	index, err := json.Marshal(runIndex(turns, "transcript", ""))
	if err != nil {
		t.Fatal(err)
	}
	indexText := string(index)
	if !strings.Contains(indexText, `"redacted_blocks":1`) || !strings.Contains(indexText, `"thinking_chars":0`) {
		t.Fatalf("index does not report unreadable reasoning accurately: %s", indexText)
	}
}

func TestReadOpenAIReasoningSummaryShowsProviderTextAndKeepsContinuationOpaque(t *testing.T) {
	turns := []Turn{{Response: &seam.Content{Blocks: []seam.ContentBlock{{
		Type:         seam.ContentBlockReasoning,
		Text:         "Provider supplied summary.",
		Data:         json.RawMessage(`[{"type":"summary_text","text":"Provider supplied summary."}]`),
		ProviderPart: &seam.ProviderPartState{Format: seam.OpenAIEncryptedReasoningV1, Signature: "sealed-continuation-never-render"},
	}}}}}
	result, err := runRead(context.Background(), turns, "transcript", []int{1}, "")
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "Provider supplied summary.") || strings.Contains(string(body), "sealed-continuation-never-render") {
		t.Fatalf("provider summary was not readable or opaque state leaked: %s", body)
	}
	index, err := json.Marshal(runIndex(turns, "transcript", ""))
	if err != nil || !strings.Contains(string(index), `"thinking_chars":26`) {
		t.Fatalf("index did not count provider summary text: %s err=%v", index, err)
	}
}
