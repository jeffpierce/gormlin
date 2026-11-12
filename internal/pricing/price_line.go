package pricing

import (
	"github.com/jeffpierce/gormlin/internal/provider/openai/documentedlimits"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// PriceLine is the one answer to "how large can a request's input be before
// the vendor bills the whole request at a higher rate": the largest input
// still billed at the lower standard rate, for the exact model. It is read
// from the latest snapshot's standard-tier input rows (the lower band's
// upper edge is the line plus one). Only OpenAI has a second source: when
// the snapshot carries no usable band for the model, the documented tier
// applies, the same fallback documentedBand gives a banded estimate.
//
// found is false when the model has no price line, and also when the vendor
// has no snapshot yet (SnapshotAvailable tells the two apart).
func (s *Store) PriceLine(vendorID, vendorModelID string) (seam.PriceLine, bool) {
	vendor, ok := seam.PricingSourceVendorID(vendorID)
	if !ok || vendorModelID == "" {
		return seam.PriceLine{}, false
	}
	snapshot := s.mem.latestSnapshot(vendor)
	if snapshot == nil {
		return seam.PriceLine{}, false
	}
	if line := snapshotPriceLine(snapshot, vendor, vendorModelID); line > 0 {
		return seam.PriceLine{Tokens: line, SourceURL: snapshot.SourceURL, Basis: seam.PriceLineBasisSnapshot}, true
	}
	if vendor == "openai" {
		if limit, found := documentedlimits.InputTokenLimit(vendorModelID); found && limit.PriceTierInputTokens > 0 {
			return seam.PriceLine{Tokens: limit.PriceTierInputTokens, SourceURL: limit.PriceTierDocURL,
				Basis: seam.PriceLineBasisDocumented}, true
		}
	}
	return seam.PriceLine{}, false
}

// SnapshotAvailable reports whether pricing holds a snapshot for the vendor.
// Without one no model has a price line, which is a startup state, not a fact
// about the model.
func (s *Store) SnapshotAvailable(vendorID string) bool {
	vendor, ok := seam.PricingSourceVendorID(vendorID)
	return ok && s.mem.latestSnapshot(vendor) != nil
}

// snapshotPriceLine is the smallest upper edge, minus one, of the model's
// lower-band standard input rows; zero when the snapshot names none.
func snapshotPriceLine(snapshot *seam.PricingSnapshot, vendor, model string) int64 {
	var line int64
	for i := range snapshot.Rates {
		r := &snapshot.Rates[i]
		named := r.VendorModelID == model
		if vendor == "ollama" { // Ollama rows are matched to a model by their own rule
			named = ollamaRateMatchesModel(r, model)
		}
		if r.VendorID != vendor || !named || r.ServiceTier != "standard" ||
			r.Category != "input" || !r.Available || r.ContextBand == "" ||
			r.ContextMinInclusive != nil || r.ContextMaxExclusive == nil || *r.ContextMaxExclusive < 2 {
			continue
		}
		if edge := *r.ContextMaxExclusive - 1; line == 0 || edge < line {
			line = edge
		}
	}
	return line
}
