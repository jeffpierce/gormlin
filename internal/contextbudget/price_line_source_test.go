package contextbudget

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider/openai/documentedlimits"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// fakePriceLines stands in for published pricing: the OpenAI documented tier
// (the pricing store's own fallback) plus any explicit lines.
type fakePriceLines struct {
	snapshot bool
	lines    map[string]int64
}

func (f fakePriceLines) SnapshotAvailable(string) bool { return f.snapshot }

func (f fakePriceLines) PriceLine(vendor, model string) (seam.PriceLine, bool) {
	if n, ok := f.lines[vendor+"/"+model]; ok {
		return seam.PriceLine{Tokens: n, SourceURL: "test://pricing"}, true
	}
	if vendor == seam.PricingSourceOpenAI {
		if l, ok := documentedlimits.InputTokenLimit(model); ok && l.PriceTierInputTokens > 0 {
			return seam.PriceLine{Tokens: l.PriceTierInputTokens, SourceURL: l.PriceTierDocURL}, true
		}
	}
	return seam.PriceLine{}, false
}

func installPriceLines(t *testing.T, f fakePriceLines) {
	t.Helper()
	SetPriceLineSource(f, nil)
	t.Cleanup(func() { SetPriceLineSource(nil, nil) })
}
