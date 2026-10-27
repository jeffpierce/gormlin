package usage

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Old receipts are retained evidence, never reconstructed pre-dispatch intent.
// Their final usage blob cannot prove coverage across earlier tool requests.
func (s *Store) ImportHistorical(ctx context.Context) (int, error) {
	// Receipts no longer exist, so there is nothing to import.
	s.log.Debug("usage: historical import skipped", "module", "usage", "decision", "no_receipts_home")
	return 0, nil
}

func historicalCounters(source string, raw json.RawMessage) seam.UsageCounters {
	var m map[string]*int64
	if json.Unmarshal(raw, &m) != nil {
		return seam.UsageCounters{}
	}
	// Only this known old codec stored already-inclusive input. All other legacy
	// sources keep their numeric evidence without guessing its normalization.
	if source != "codex.app-server.turn/tokenUsage" {
		return seam.UsageCounters{}
	}
	c := seam.UsageCounters{InputTokens: m["input_tokens"], OutputTokens: m["output_tokens"], CacheReadTokens: m["cached_input_tokens"], ReasoningTokens: m["reasoning_output_tokens"], TotalTokens: m["total_tokens"]}
	if validateCounters(c) != nil {
		return seam.UsageCounters{}
	}
	return c
}
