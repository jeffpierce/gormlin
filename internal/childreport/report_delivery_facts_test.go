package childreport

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The parent model reads only the compact view, so the fan-in delivery facts
// (no final text, and the folded quiet-turn count) must survive the projection,
// and a finished answer must project exactly as before.
func TestCompactProviderViewCarriesFanInDeliveryFacts(t *testing.T) {
	envelope := func(transcript, quiet map[string]any, response any) string {
		obs := map[string]any{"result_id": "r1", "outcome": "completed", "transcript": transcript}
		if quiet != nil {
			obs["quiet_turns"] = quiet
		}
		if response != nil {
			obs["response"] = response
		}
		raw, _ := json.Marshal(map[string]any{"schema_version": seam.ChildResultInputSchema, "observation": obs})
		return string(raw)
	}
	var idle struct {
		Observation compactObservation `json:"observation"`
	}
	text := CompactProviderView(seam.TextContent(envelope(map[string]any{"final_text": "absent", "final_text_note": "went idle", "transcript_blocks": 9},
		map[string]any{"count": 3, "last_result_id": "q3", "note": "3 quiet"}, nil))).Blocks[0].Text
	if err := json.Unmarshal([]byte(text), &idle); err != nil {
		t.Fatalf("projection does not decode: %v: %s", err, text)
	}
	got := idle.Observation
	if got.FinalText != "absent" || got.FinalTextNote != "went idle" || got.QuietTurns == nil || got.QuietTurns.Count != 3 || got.QuietTurns.LastResultID != "q3" {
		t.Fatalf("delivery facts missing from the parent's view: %s", text)
	}
	if strings.Contains(text, "transcript_blocks") {
		t.Fatalf("transcript counts leaked into the parent's view: %s", text)
	}
	answered := CompactProviderView(seam.TextContent(envelope(map[string]any{"final_text": "present"}, nil, seam.TextContent("done")))).Blocks[0].Text
	if strings.Contains(answered, "final_text") || strings.Contains(answered, "quiet_turns") || !strings.Contains(answered, "done") {
		t.Fatalf("a finished answer projects differently: %s", answered)
	}
}
