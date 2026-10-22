package pricing

import (
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// logEstimate records how one retained estimate was priced: the band the
// request's input selected, the threshold, and where each applied price came
// from. A long-context request left unpriced is a warning: that turn was
// billed at a premium Gormlin cannot state.
func (s *Store) logEstimate(e seam.PricingEstimate, request seam.PricingEstimateRequest) {
	attrs := []any{"module", "pricing", "operation_id", string(e.EstimateID), "attempt_id", string(e.AttemptID),
		"vendor_id", e.VendorID, "vendor_model_id", e.VendorModelID, "service_tier", e.ServiceTier,
		"snapshot_id", string(e.SnapshotID), "recalculation_of", string(e.OriginalEstimateID),
		"input_tokens", tokenAttr(request.Counters.InputTokens), "context_band", e.ContextBand,
		"context_threshold_tokens", thresholdAttr(e.ContextThresholdTokens), "context_band_basis", e.ContextBandBasis,
		"rate_source", e.RateSource, "rate_sources", componentSources(e.Components),
		"coverage", e.Coverage, "missing_categories", strings.Join(e.MissingCategories, ",")}
	if e.Coverage != "complete" && bandGap(e.MissingCategories) {
		s.log.Warn("pricing estimate left a context-banded request unpriced", attrs...)
		return
	}
	s.log.Debug("pricing estimate calculated", attrs...)
}

func thresholdAttr(v *int64) any {
	if v == nil {
		return "none"
	}
	return *v
}

func tokenAttr(v *int64) any {
	if v == nil {
		return "unknown"
	}
	return *v
}

// componentSources lists category=source pairs so mixed sources stay legible.
func componentSources(components []seam.PricingComponent) string {
	parts := make([]string, 0, len(components))
	for _, c := range components {
		if c.RateSource != "" {
			parts = append(parts, c.Category+"="+c.RateSource)
		}
	}
	return strings.Join(parts, ",")
}

func bandGap(missing []string) bool {
	for _, m := range missing {
		for _, reason := range []string{"long_context_", "context_threshold_unpublished", "context_split_unresolved", "context_band_unknown"} {
			if strings.Contains(m, reason) {
				return true
			}
		}
	}
	return false
}
