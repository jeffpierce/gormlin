package pricing

import (
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// logEstimate records how one retained estimate was priced: the band the
// request's input selected, the threshold, and where each applied price came
// from. A long-context request left unpriced is a warning: that turn was
// billed at a premium Gormlin cannot state.
func (s *Store) logEstimate(e seam.PricingEstimate, request seam.PricingEstimateRequest, snapshot *seam.PricingSnapshot) {
	operationID := request.OperationID
	if operationID == "" {
		operationID = e.EstimateID
	}
	attrs := []any{"module", "pricing", "operation_id", string(operationID), "estimate_id", string(e.EstimateID), "attempt_id", string(e.AttemptID),
		"vendor_id", e.VendorID, "vendor_model_id", e.VendorModelID, "service_tier", e.ServiceTier,
		"snapshot_id", string(e.SnapshotID), "recalculation_of", string(e.OriginalEstimateID),
		"input_tokens", tokenAttr(request.Counters.InputTokens), "counters_scope", countersScope(request),
		"last_request_input_tokens", lastRequestInput(request), "context_band", e.ContextBand,
		"context_threshold_tokens", thresholdAttr(e.ContextThresholdTokens), "context_band_basis", e.ContextBandBasis,
		"context_band_request_input_tokens", thresholdAttr(e.ContextBandRequestInputTokens),
		"context_band_input_shares", bandInputShares(e.Components),
		"rate_source", e.RateSource, "rate_sources", componentSources(e.Components),
		"coverage", e.Coverage, "missing_categories", strings.Join(e.MissingCategories, ",")}
	decision, cause := "priced", "published_rate_snapshot"
	if e.Coverage == "partial" {
		decision, cause = "partially_priced", strings.Join(e.MissingCategories, ",")
	} else if e.Coverage != "complete" {
		decision, cause = "unpriced", strings.Join(e.MissingCategories, ",")
	}
	if e.VendorID == "ollama" && request.IntendedClass == "local" {
		decision, cause = "priced", "local inference"
	}
	// Every retained estimate logs this receipt, so a fully priced one is Debug.
	// A partially priced or unpriced one is the decision a person acts on: Info.
	observed := append(attrs, "receipt", true, "decision", decision, "cause", cause,
		"rate_basis", estimateRateBasis(e.Components), "rate_periods", estimateRatePeriods(e.Components))
	if decision == "priced" {
		s.log.Debug("pricing.estimate.observed", observed...)
	} else {
		s.log.Info("pricing.estimate.observed", observed...)
	}
	if e.VendorID == "ollama" && request.IntendedClass != "local" && !hasOllamaRateRow(request, snapshot) {
		s.log.Info("Ollama cloud pricing rate row missing", "module", "pricing", "receipt", true, "effect", "the request is shown unpriced", "operation_id", string(operationID),
			"estimate_id", string(e.EstimateID), "attempt_id", string(e.AttemptID),
			"decision", "left_unpriced", "cause", "no_exact_model_rate_row", "vendor_model_id", e.VendorModelID)
	}
	if e.Coverage != "complete" && bandGap(e.MissingCategories) {
		s.log.Info("pricing estimate left a context-banded request unpriced", append(attrs, "receipt", true, "effect", "the request is shown unpriced")...)
	}
	if turnBandUnknown(e.MissingCategories) {
		s.log.Info("pricing estimate could not tell which of a turn's requests were over the price threshold",
			append(attrs, "receipt", true, "effect", "the turn is shown partially priced; tokens of requests of unknown size are priced at the standard rate")...)
	}
	s.log.Debug("pricing estimate calculated", attrs...)
}

func estimateRateBasis(components []seam.PricingComponent) string {
	parts := make([]string, 0, len(components))
	for _, component := range components {
		basis := component.RateBasis
		if basis == "" {
			basis = component.RatePeriod
		}
		if basis == "" {
			basis = "published_category_rate"
		}
		if component.RatePeriod != "" && component.RateBasis != "" {
			basis = component.RatePeriod + ":" + component.RateBasis
		}
		parts = append(parts, component.Category+"="+basis)
	}
	sort.Strings(parts)
	return strings.Join(parts, ",")
}

func estimateRatePeriods(components []seam.PricingComponent) string {
	parts := make([]string, 0, len(components))
	for _, component := range components {
		if component.RatePeriod != "" {
			parts = append(parts, component.Category+"="+component.RatePeriod)
		}
	}
	sort.Strings(parts)
	return strings.Join(parts, ",")
}

func hasOllamaRateRow(request seam.PricingEstimateRequest, snapshot *seam.PricingSnapshot) bool {
	if snapshot == nil {
		return false
	}
	for _, rate := range snapshot.Rates {
		if ollamaRateMatchesModel(&rate, request.VendorModelID) && rate.ServiceTier == request.ServiceTier {
			return true
		}
	}
	return false
}

func thresholdAttr(v *int64) any {
	if v == nil {
		return "none"
	}
	return *v
}

func tokenAttr(v *int64) any {
	if v == nil {
		return "unobserved"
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
		for _, reason := range []string{"long_context_", "context_threshold_unpublished", "context_split_unresolved", "context_band_unresolved"} {
			if strings.Contains(m, reason) {
				return true
			}
		}
	}
	return false
}
