package routing

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Real OpenRouter IDs (tier-research raw/or_ids.tsv, 2026-11-05): the host
// prefix names the maker the research recorded, the row for the chosen
// version gives the level, and an older version is superseded, never placed.
func TestOpenRouterIDsTakeTheirResearchedLevels(t *testing.T) {
	models := listed("z-ai/glm-5.3", "z-ai/glm-5.2", "z-ai/glm-5.3-flash", "x-ai/grok-4.7", "x-ai/grok-4.6", "meta/muse-spark-open",
		"deepseek/deepseek-v4.1-flash-1017", "deepseek/deepseek-v4-flash-0731", "moonshotai/kimi-k3", "google/gemini-4-argon",
		"openrouter/glm-5.3")
	var excluded []AutoExclusion
	byLevel, _ := currentModels(models, "", &excluded)
	got := map[string]string{}
	for level, current := range byLevel {
		for _, c := range current {
			got[c.id] = string(rune('0'+level)) + " " + c.vendor
		}
	}
	want := map[string]string{"z-ai/glm-5.3": "2 z-ai", "z-ai/glm-5.3-flash": "0 z-ai", "x-ai/grok-4.7": "2 x-ai",
		"meta/muse-spark-open": "1 meta", "deepseek/deepseek-v4.1-flash-1017": "0 deepseek", "moonshotai/kimi-k3": "2 moonshotai",
		"google/gemini-4-argon": "3 google"}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("%s: level and vendor %q, want %q", id, got[id], w)
		}
	}
	reasons := map[string]string{}
	for _, e := range excluded {
		reasons[e.ModelID] = e.Reason
	}
	if !strings.HasPrefix(reasons["z-ai/glm-5.2"], "superseded_by: z-ai/glm-5.3") ||
		!strings.HasPrefix(reasons["x-ai/grok-4.6"], "superseded_by: x-ai/grok-4.7") ||
		!strings.HasPrefix(reasons["deepseek/deepseek-v4-flash-0731"], "superseded_by: deepseek/deepseek-v4.1-flash-1017") ||
		!strings.HasPrefix(reasons["openrouter/glm-5.3"], ExcludedNotInMap) {
		t.Fatalf("excluded = %v", reasons)
	}
}

// Two current models of one vendor at one level: the one the map names
// exactly wins over a variant it places by prefix, whatever the listing order.
func TestSameVendorTiePrefersTheModelTheMapNames(t *testing.T) {
	models := listed("openai/gpt-6-luna-pro", "openai/gpt-6-luna:batch", "openai/gpt-6-luna", "anthropic/claude-haiku-5.5")
	view := BuildAuto(seam.RouteModelIntent{PoolID: seam.AutoPoolID}, "", "", models, []string{"openai", "anthropic"})
	if view.Levels[0].Model != "openai/gpt-6-luna" {
		t.Fatalf("level 0 = %+v", view.Levels[0])
	}
}
