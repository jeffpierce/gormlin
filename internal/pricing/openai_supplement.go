package pricing

import (
	"context"
	"strings"
)

// pageSupplement is a second published document read in the same refresh as
// the vendor's HTML page. For OpenAI it is the markdown rendition of the
// pricing page, the only server-delivered copy of the long-context prices.
// An OpenAI-compatible host's linked are the documents its page needs, by URL.
type pageSupplement struct {
	url, sha256, fetchCause string
	body                    []byte
	linked                  map[string]string
}

func (s *Store) fetchSupplement(ctx context.Context, vendor string, page []byte) (*pageSupplement, error) {
	if vendor != "openai" {
		linked, err := s.fetchLinked(ctx, vendor, page)
		return &pageSupplement{linked: linked}, err
	}
	body, hash, err := fetchDocument(ctx, s.client, openAIMarkdownURL, "text/markdown")
	out := &pageSupplement{url: openAIMarkdownURL, body: body, sha256: hash}
	if err != nil {
		out.fetchCause = err.Error()
	}
	return out, nil
}

// bandAttrs extends the refresh receipt with how the context bands resolved.
func bandAttrs(vendor string, report openAIBandReport) []any {
	if vendor != "openai" {
		return nil
	}
	return []any{"long_context_source_url", report.SupplementURL, "long_context_source_state", report.SupplementState,
		"long_context_source_sha256", report.SupplementSHA256, "long_context_source_cause", report.SupplementCause,
		"context_threshold_tokens", report.ThresholdTokens, "context_threshold_source", report.ThresholdSource,
		"banded_model_count", report.BandedModels, "page_long_rate_count", report.PageLongRates,
		"markdown_band_row_count", report.MarkdownRows, "markdown_long_rate_count", report.MarkdownLongRates,
		"markdown_rows_without_page_row", strings.Join(report.UnmatchedRows, ","),
		"unbounded_band_rate_count", report.UnboundedRates}
}

// logBandWarnings names every reason a long-context request could come back
// unpriced from this snapshot, at the refresh that caused it.
func (s *Store) logBandWarnings(operationID, vendor string, report openAIBandReport) {
	if vendor != "openai" {
		return
	}
	base := []any{"module", "pricing", "operation_id", operationID, "vendor_id", vendor}
	if report.SupplementState != "joined" {
		s.log.Warn("published long-context prices unavailable; long-context requests stay unpriced",
			append(base, "effect", "long-context requests on this vendor are shown unpriced", "long_context_source_url", report.SupplementURL, "long_context_source_state", report.SupplementState,
				"long_context_source_cause", report.SupplementCause)...)
	}
	if len(report.Conflicts) > 0 {
		s.log.Warn("published pricing sources disagree; affected bands stay unpriced",
			append(base, "effect", "the affected context bands are shown unpriced", "conflicts", strings.Join(report.Conflicts, ","))...)
	}
	if len(report.DocumentedDisagreements) > 0 {
		s.log.Warn("published price-tier threshold differs from the documented model tier; billing follows the pricing page",
			append(base, "effect", "billing follows the pricing page, which may differ from the documented tier", "disagreements", strings.Join(report.DocumentedDisagreements, ","))...)
	}
	if report.UnboundedRates > 0 {
		s.log.Warn("context-banded rates have no published threshold; those bands stay unpriced",
			append(base, "effect", "those context bands are shown unpriced", "unbounded_band_rate_count", report.UnboundedRates)...)
	}
}
