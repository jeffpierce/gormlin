package onboardingkey

import (
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The composer reads capabilities.effort.{levels,default,basis.kind,basis.model}
// (frontend/src/bridge/modelCapabilities.ts); this pins that wire shape for
// each kind of OpenAI listing entry.
func TestDecodeOpenAIAttachesEffortWithBasis(t *testing.T) {
	models, err := decodeOpenAI([]byte(`{"data":[{"id":"gpt-6-luna"},{"id":"gpt-5.5-2026-04-23"},{"id":"gpt-6-luna-mini"},{"id":"gpt-4.1"},{"id":"whisper-1"}]}`))
	if err != nil || len(models) != 5 {
		t.Fatalf("decode: %v %d", err, len(models))
	}
	want := []string{
		`{"supported":true,"levels":{"high":{"supported":true},"low":{"supported":true},"max":{"supported":true},"medium":{"supported":true},"none":{"supported":true},"xhigh":{"supported":true}},"default":"medium","basis":{"kind":"published","model":"gpt-6-luna","source_url":"https://developers.openai.com/api/docs/models/gpt-6-luna"}}`,
		`{"supported":true,"levels":{"high":{"supported":true},"low":{"supported":true},"medium":{"supported":true},"none":{"supported":true},"xhigh":{"supported":true}},"default":"medium","basis":{"kind":"published","model":"gpt-5.5","source_url":"https://developers.openai.com/api/docs/models/gpt-5.5"}}`,
		`{"levels":{"high":{},"low":{},"medium":{}},"basis":{"kind":"family"}}`,
		`{"supported":false,"basis":{"kind":"not_reasoning","model":"gpt-4.1","source_url":"https://developers.openai.com/api/docs/models/gpt-4.1"}}`,
		`{"basis":{"kind":"unrecognized"}}`,
	}
	for i, model := range models {
		raw, _ := json.Marshal(model.Capabilities.Effort)
		if string(raw) != want[i] {
			t.Fatalf("%s effort:\n got %s\nwant %s", model.ID, raw, want[i])
		}
	}
	if got := seam.AdvertisedEffortLevels(models[2].Capabilities.Effort); len(got.Levels) != 3 || got.Default != "" {
		t.Fatalf("family levels: %+v", got)
	}
}
