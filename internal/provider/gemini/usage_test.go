package gemini

import (
	"encoding/json"
	"math"
	"testing"
)

func TestUsageObservationInfersThoughtInclusiveOutputFromH187Facts(t *testing.T) {
	got := usageObservation(map[string]int64{
		"prompt_token_count":     3362,
		"candidates_token_count": 8,
		"total_token_count":      3370,
	}, "h187-first", true)
	if got.Counters.OutputTokens == nil || *got.Counters.OutputTokens != 8 {
		t.Fatalf("output_tokens = %#v, want 8", got.Counters.OutputTokens)
	}
	if got.Counters.ReasoningTokens != nil {
		t.Fatalf("reasoning_tokens = %#v, want unknown", got.Counters.ReasoningTokens)
	}
	if !got.Complete || got.EvidenceClass != "gormlin_inferred" || got.Reason != "output_from_total_and_prompt" {
		t.Fatalf("inferred observation metadata = %#v", got)
	}
	assertCanonicalOutputFact(t, got.RawFacts, 8)

	finalTurn := usageObservation(map[string]int64{
		"prompt_token_count":     3402,
		"candidates_token_count": 35,
		"total_token_count":      3437,
	}, "h187-final", true)
	if finalTurn.Counters.OutputTokens == nil || *finalTurn.Counters.OutputTokens != 35 || finalTurn.Reason != "output_from_total_and_prompt" {
		t.Fatalf("final-turn inferred observation = %#v", finalTurn)
	}
}

func TestUsageObservationKeepsExplicitReasoningAndChecksTotal(t *testing.T) {
	got := usageObservation(map[string]int64{
		"prompt_token_count":     2,
		"candidates_token_count": 10,
		"thoughts_token_count":   3,
		"total_token_count":      15,
	}, "reasoning", true)
	if got.Counters.OutputTokens == nil || *got.Counters.OutputTokens != 13 || got.Counters.ReasoningTokens == nil || *got.Counters.ReasoningTokens != 3 {
		t.Fatalf("counters = %#v, want output 13 and reasoning 3", got.Counters)
	}
	if !got.Complete || got.EvidenceClass != "gormlin_inferred" || got.Reason != "output_includes_thoughts" {
		t.Fatalf("explicit reasoning metadata = %#v", got)
	}
	assertCanonicalOutputFact(t, got.RawFacts, 13)
}

func TestUsageObservationLeavesOutputUnknownWithoutTotal(t *testing.T) {
	got := usageObservation(map[string]int64{
		"prompt_token_count":     2,
		"candidates_token_count": 10,
	}, "missing-total", true)
	if got.Counters.OutputTokens != nil || got.Complete || got.Reason != "reasoning_count_missing" {
		t.Fatalf("missing-total observation = %#v", got)
	}
}

func TestUsageObservationRejectsContradictoryTotals(t *testing.T) {
	tests := []struct {
		name  string
		facts map[string]int64
	}{
		{
			name: "explicit thoughts",
			facts: map[string]int64{
				"prompt_token_count": 2, "candidates_token_count": 10,
				"thoughts_token_count": 3, "total_token_count": 14,
			},
		},
		{
			name: "hidden thoughts below candidates",
			facts: map[string]int64{
				"prompt_token_count": 10, "candidates_token_count": 8,
				"total_token_count": 15,
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := usageObservation(test.facts, "contradiction", true)
			if got.Counters.OutputTokens != nil || got.Complete || got.Reason != "usage_total_contradiction" {
				t.Fatalf("contradictory observation = %#v", got)
			}
			assertNoCanonicalOutputFact(t, got.RawFacts)
		})
	}
}

func TestUsageObservationRejectsOutputOverflow(t *testing.T) {
	got := usageObservation(map[string]int64{
		"prompt_token_count":     0,
		"candidates_token_count": math.MaxInt64,
		"thoughts_token_count":   1,
		"total_token_count":      math.MaxInt64,
	}, "overflow", true)
	if got.Counters.OutputTokens != nil || got.Complete || got.Reason != "output_token_overflow" {
		t.Fatalf("overflow observation = %#v", got)
	}
	assertNoCanonicalOutputFact(t, got.RawFacts)
}

func assertCanonicalOutputFact(t *testing.T, raw json.RawMessage, want int64) {
	t.Helper()
	var facts map[string]int64
	if err := json.Unmarshal(raw, &facts); err != nil {
		t.Fatalf("decode raw facts: %v", err)
	}
	if got, ok := facts["canonical_output_token_count"]; !ok || got != want {
		t.Fatalf("canonical_output_token_count = %d, present=%t, want %d", got, ok, want)
	}
}

func assertNoCanonicalOutputFact(t *testing.T, raw json.RawMessage) {
	t.Helper()
	var facts map[string]int64
	if err := json.Unmarshal(raw, &facts); err != nil {
		t.Fatalf("decode raw facts: %v", err)
	}
	if _, ok := facts["canonical_output_token_count"]; ok {
		t.Fatalf("contradictory facts fabricated canonical output: %s", raw)
	}
}
