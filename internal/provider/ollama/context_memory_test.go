package ollama

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestSlidingWindowKVEstimateCapsAtTheLargestFitting1024Tokens(t *testing.T) {
	info := map[string]json.RawMessage{
		"general.architecture":                    json.RawMessage(`"gemma4"`),
		"gemma4.block_count":                      json.RawMessage(`6`),
		"gemma4.attention.head_count_kv":          json.RawMessage(`2`),
		"gemma4.attention.key_length":             json.RawMessage(`4`),
		"gemma4.attention.value_length":           json.RawMessage(`4`),
		"gemma4.attention.sliding_window":         json.RawMessage(`1024`),
		"gemma4.attention.sliding_window_pattern": json.RawMessage(`[true,false]`),
		"gemma4.attention.key_length_swa":         json.RawMessage(`2`),
		"gemma4.attention.value_length_swa":       json.RawMessage(`2`),
	}
	profile := parseKVCacheProfile(info)
	if !profile.known {
		t.Fatalf("KV facts were not parsed: %s", profile.cause)
	}
	if got := profile.bytesForContext(2048); got != 245760 {
		t.Fatalf("sliding/full attention KV estimate = %v, want 245760", got)
	}
	estimate := estimateContextMemoryWindow(8192, 100, profile, 750100, nil)
	if !estimate.known || estimate.capTokens != 2048 || estimate.chosenTokens != 2048 || estimate.source != "memory_capped_context" {
		t.Fatalf("window estimate = %+v, want 2048-token memory cap", estimate)
	}
	tooSmall := estimateContextMemoryWindow(8192, 100, profile, 200100, nil)
	if !tooSmall.known || tooSmall.capTokens != 0 || tooSmall.chosenTokens != 0 || tooSmall.source != "memory_cap_below_minimum" {
		t.Fatalf("sub-1024 allowance = %+v, want no fitting context", tooSmall)
	}
}

// A missing trained context never blocks the turn: num_ctx is left to Ollama,
// the decision is named, and the meter fact says so (project lead, 2026-10-21).
func TestMissingTrainedContextLeavesWindowToOllamaByName(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	plan := (&Adapter{local: true}).planContextWindow(context.Background(), log, seam.DispatchRequest{}, dispatchFacts{})
	if plan.numCtx != 0 || plan.decisionSource != ollamaDefaultWindowSource {
		t.Fatalf("unresolved trained context plan = %+v, want num_ctx unsent and source %q", plan, ollamaDefaultWindowSource)
	}
	if facts := withContextWindow(nil, plan); facts[ModelOllamaDefaultWindowFact] != 1 {
		t.Fatalf("facts = %v, want %s=1", facts, ModelOllamaDefaultWindowFact)
	}
}
