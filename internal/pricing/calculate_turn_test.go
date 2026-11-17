package pricing

import (
	"math/big"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func turnCounters(input, cached, output int64) seam.UsageCounters {
	writes := int64(0)
	return seam.UsageCounters{InputTokens: &input, CacheReadTokens: &cached, CacheWriteTokens: &writes, OutputTokens: &output}
}

// The measured Codex turn: 332,991 input tokens summed over the turn's
// requests, the last request 118,337, threshold 272,000. No request was over
// the threshold, so the whole turn is priced at the standard (short-context)
// rate, decided from 118,337. Priced as one request, the same sum would have
// selected the long-context rate.
func TestSummedCodexTurnIsBandedByItsRequestsNotItsSum(t *testing.T) {
	snapshot := bandedSnapshot(t, &pageSupplement{url: openAIMarkdownURL, sha256: "test", body: []byte(openAIBandedMarkdown)})
	turn, last := turnCounters(332_991, 319_872, 618), turnCounters(118_337, 109_184, 211)
	request := seam.PricingEstimateRequest{AttemptID: "attempt-turn", AccountID: "account", RouteInstanceID: "route",
		VendorID: "openai", VendorModelID: "gpt-6-luna", ServiceTier: "standard", Kind: seam.PricingAPIEquivalent,
		UsageCoverage: "complete", Counters: turn, SummedTurn: &seam.PricingSummedTurn{LastRequest: &last}}
	e := estimateResult(request, snapshot, "")
	if e.Coverage != "complete" || e.ContextBand != bandShort || e.ContextAboveThreshold || e.ContextThresholdTokens == nil || *e.ContextThresholdTokens != 272_000 {
		t.Fatalf("band = %s above %v threshold %v coverage %s missing %v", e.ContextBand, e.ContextAboveThreshold, e.ContextThresholdTokens, e.Coverage, e.MissingCategories)
	}
	if e.ContextBandBasis != "last_request_input_tokens" || e.ContextBandRequestInputTokens == nil || *e.ContextBandRequestInputTokens != 118_337 {
		t.Fatalf("basis = %q from %v", e.ContextBandBasis, e.ContextBandRequestInputTokens)
	}
	// gpt-6-luna standard rates in openAIBandedMarkdown: input 0.1, cached 0.01, output 0.5 per million.
	want := new(big.Rat).Add(big.NewRat((332_991-319_872)*10, 100_000_000), big.NewRat(319_872, 100_000_000))
	want.Add(want, big.NewRat(618*5, 10_000_000))
	if e.Amount == nil {
		t.Fatalf("amount nil, missing %v", e.MissingCategories)
	}
	if got, ok := new(big.Rat).SetString(*e.Amount); !ok || got.Cmp(want) != 0 {
		t.Fatalf("amount = %s, want the whole turn at the standard rate %s", *e.Amount, want.FloatString(8))
	}
	request.SummedTurn = nil
	if one := estimateResult(request, snapshot, ""); one.ContextBand != bandLong || one.ContextBandBasis != "request_input_tokens" {
		t.Fatalf("one request of 332,991 = %s %s", one.ContextBand, one.ContextBandBasis)
	}
}
