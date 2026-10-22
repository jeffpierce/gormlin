package openai

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestOpenAIUsageCacheWriteTokensAreCapturedAndObserved(t *testing.T) {
	tests := []struct {
		name   string
		source string
		raw    string
		decode func([]byte) (*seam.Usage, error)
	}{
		{
			name:   "chat completions",
			source: "openai.chat.completions",
			raw:    `{"prompt_tokens":30,"completion_tokens":5,"total_tokens":35,"prompt_tokens_details":{"cached_tokens":9,"cache_write_tokens":4}}`,
			decode: func(raw []byte) (*seam.Usage, error) {
				var value usageWire
				if err := json.Unmarshal(raw, &value); err != nil {
					return nil, err
				}
				return usageView(&value)
			},
		},
		{
			name:   "responses",
			source: "openai.responses",
			raw:    `{"input_tokens":30,"output_tokens":5,"total_tokens":35,"input_tokens_details":{"cached_tokens":9,"cache_write_tokens":4}}`,
			decode: func(raw []byte) (*seam.Usage, error) {
				var value responsesUsage
				if err := json.Unmarshal(raw, &value); err != nil {
					return nil, err
				}
				return responsesUsageView(&value)
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			usage, err := test.decode([]byte(test.raw))
			if err != nil || usage == nil {
				t.Fatalf("usage decode: usage=%+v err=%v", usage, err)
			}
			var facts map[string]int64
			if err := json.Unmarshal(usage.Facts, &facts); err != nil {
				t.Fatal(err)
			}
			if facts["prompt_tokens"] != 30 || facts["cached_tokens"] != 9 || facts["cache_write_tokens"] != 4 {
				t.Fatalf("numeric facts lost input/cache breakdown: %s", usage.Facts)
			}
			observer := &tierObserver{}
			if err := observeUsageSource(context.Background(), observer, usage, "request", true, "", test.source); err != nil {
				t.Fatal(err)
			}
			got := observer.observation
			if got.Counters.InputTokens == nil || *got.Counters.InputTokens != 30 || got.Counters.CacheReadTokens == nil || *got.Counters.CacheReadTokens != 9 ||
				got.Counters.CacheWriteTokens == nil || *got.Counters.CacheWriteTokens != 4 || !got.Complete {
				t.Fatalf("usage observation lost cache-write count: %+v", got)
			}
			var observedFacts map[string]int64
			if err := json.Unmarshal(got.RawFacts, &observedFacts); err != nil || observedFacts["cache_write_tokens"] != 4 {
				t.Fatalf("raw numeric facts lost cache-write count: facts=%s err=%v", got.RawFacts, err)
			}
		})
	}
}

func TestOpenAIUsageCacheWriteNilZeroAndNegative(t *testing.T) {
	missing, err := usageFacts(&usageWire{})
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := missing["cache_write_tokens"]; exists {
		t.Fatalf("missing cache-write count became known: %#v", missing)
	}

	zero := int64(0)
	present, err := usageFacts(&usageWire{PromptDetails: struct {
		CachedTokens     *int64 `json:"cached_tokens"`
		CacheWriteTokens *int64 `json:"cache_write_tokens"`
	}{CacheWriteTokens: &zero}})
	if err != nil {
		t.Fatal(err)
	}
	if value, exists := present["cache_write_tokens"]; !exists || value != 0 {
		t.Fatalf("explicit zero was lost: %#v", present)
	}

	var missingWire usageWire
	if err := json.Unmarshal([]byte(`{"prompt_tokens":3,"completion_tokens":1}`), &missingWire); err != nil {
		t.Fatal(err)
	}
	missingUsage, err := usageView(&missingWire)
	if err != nil {
		t.Fatal(err)
	}
	missingObserver := &tierObserver{}
	if err := observeUsageSource(context.Background(), missingObserver, missingUsage, "request", true, "", "openai.chat.completions"); err != nil {
		t.Fatal(err)
	}
	if missingObserver.observation.Counters.CacheWriteTokens != nil {
		t.Fatalf("missing cache-write count became zero: %+v", missingObserver.observation.Counters)
	}

	var zeroWire usageWire
	if err := json.Unmarshal([]byte(`{"prompt_tokens":3,"completion_tokens":1,"prompt_tokens_details":{"cache_write_tokens":0}}`), &zeroWire); err != nil {
		t.Fatal(err)
	}
	zeroUsage, err := usageView(&zeroWire)
	if err != nil {
		t.Fatal(err)
	}
	zeroObserver := &tierObserver{}
	if err := observeUsageSource(context.Background(), zeroObserver, zeroUsage, "request", true, "", "openai.chat.completions"); err != nil {
		t.Fatal(err)
	}
	if zeroObserver.observation.Counters.CacheWriteTokens == nil || *zeroObserver.observation.Counters.CacheWriteTokens != 0 {
		t.Fatalf("explicit zero was lost by observation: %+v", zeroObserver.observation.Counters)
	}

	var responseMissing responsesUsage
	if err := json.Unmarshal([]byte(`{"input_tokens":3,"output_tokens":1}`), &responseMissing); err != nil {
		t.Fatal(err)
	}
	responseMissingUsage, err := responsesUsageView(&responseMissing)
	if err != nil {
		t.Fatal(err)
	}
	responseMissingObserver := &tierObserver{}
	if err := observeUsageSource(context.Background(), responseMissingObserver, responseMissingUsage, "request", true, "", "openai.responses"); err != nil {
		t.Fatal(err)
	}
	if responseMissingObserver.observation.Counters.CacheWriteTokens != nil {
		t.Fatalf("missing Responses cache-write count became zero: %+v", responseMissingObserver.observation.Counters)
	}

	var responseZero responsesUsage
	if err := json.Unmarshal([]byte(`{"input_tokens":3,"output_tokens":1,"input_tokens_details":{"cache_write_tokens":0}}`), &responseZero); err != nil {
		t.Fatal(err)
	}
	responseZeroUsage, err := responsesUsageView(&responseZero)
	if err != nil {
		t.Fatal(err)
	}
	responseZeroObserver := &tierObserver{}
	if err := observeUsageSource(context.Background(), responseZeroObserver, responseZeroUsage, "request", true, "", "openai.responses"); err != nil {
		t.Fatal(err)
	}
	if responseZeroObserver.observation.Counters.CacheWriteTokens == nil || *responseZeroObserver.observation.Counters.CacheWriteTokens != 0 {
		t.Fatalf("explicit Responses zero was lost by observation: %+v", responseZeroObserver.observation.Counters)
	}

	negative := int64(-1)
	if _, err := usageFacts(&usageWire{PromptDetails: struct {
		CachedTokens     *int64 `json:"cached_tokens"`
		CacheWriteTokens *int64 `json:"cache_write_tokens"`
	}{CacheWriteTokens: &negative}}); err == nil {
		t.Fatal("negative chat cache-write count was accepted")
	}
	if _, err := responsesUsageView(&responsesUsage{InputDetails: struct {
		CachedTokens     *int64 `json:"cached_tokens"`
		CacheWriteTokens *int64 `json:"cache_write_tokens"`
	}{CacheWriteTokens: &negative}}); err == nil {
		t.Fatal("negative Responses cache-write count was accepted")
	}
}
