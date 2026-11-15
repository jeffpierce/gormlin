package pricing

import (
	"fmt"
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider/openai/documentedlimits"
	"golang.org/x/net/html"
)

// openAIBandReport is what the refresh log says about the context bands.
type openAIBandReport struct {
	SupplementURL, SupplementSHA256, SupplementState, SupplementCause string
	MarkdownRows, MarkdownLongRates, PageLongRates, BandedModels      int
	UnboundedRates                                                    int
	UnmatchedRows, Conflicts, DocumentedDisagreements                 []string
	ThresholdTokens                                                   int64
	ThresholdSource                                                   string
}

// bandOpenAIRates gives every banded OpenAI row its published bounds. A
// model is banded when the page or its markdown publishes a long-context
// price for it, its label says "(<272K context length)", or its OpenAI model
// page documents the whole-request long-context tier (documentedlimits).
// The threshold is the page's published band definition; documentedlimits
// supplies it only when the page states none.
func bandOpenAIRates(doc *html.Node, page *parsedPage, supplement *pageSupplement) openAIBandReport {
	report := openAIBandReport{SupplementState: "not_fetched"}
	var md *openAIMarkdown
	if supplement != nil {
		report.SupplementURL, report.SupplementSHA256 = supplement.url, supplement.sha256
		if supplement.fetchCause != "" {
			report.SupplementState, report.SupplementCause = "fetch_failed", supplement.fetchCause
		} else if parsed, err := parseOpenAIMarkdown(supplement.body); err != nil {
			report.SupplementState, report.SupplementCause = "parse_failed", err.Error()
		} else {
			md = &parsed
		}
	}
	edge, source := openAIPageBoundary(doc, md, &report)
	if md != nil {
		report.SupplementState = "joined"
		joinOpenAIMarkdown(page, md, supplement, &report)
	}
	markBandedModels(page)
	applyOpenAIBounds(page, edge, source, &report)
	return report
}

// openAIPageBoundary is the first input count billed at the long rate as the
// page publishes it: legacy table tooltips, the "Context length" selector,
// and the markdown footer must all agree.
func openAIPageBoundary(doc *html.Node, md *openAIMarkdown, report *openAIBandReport) (*int64, string) {
	found, sources := map[int64]bool{}, []string{}
	_, long, ok, conflict := openAIContextBoundaryEvidence(doc)
	if ok {
		found[*long], sources = true, append(sources, "published_page_tooltip")
	}
	selector, selectorConflict := openAISelectorBoundary(doc)
	conflict = conflict || selectorConflict
	if edge := selector; edge != nil {
		found[*edge], sources = true, append(sources, "published_page_selector")
	}
	if md != nil && md.boundary != nil {
		found[*md.boundary], sources = true, append(sources, "published_page_markdown")
	}
	if len(found) != 1 || conflict {
		if len(found) > 1 || conflict {
			report.Conflicts = appendUnique(report.Conflicts, "published_context_boundaries_disagree")
			return nil, "published_context_conflict"
		}
		return nil, ""
	}
	for edge := range found {
		report.ThresholdTokens, report.ThresholdSource = edge-1, strings.Join(sources, "+")
		return &edge, report.ThresholdSource
	}
	return nil, ""
}

// openAISelectorBoundary reads the server-rendered "Context length" toggle:
// aria-label="Short: ≤272K input tokens" / "Long: >272K input tokens".
func openAISelectorBoundary(doc *html.Node) (*int64, bool) {
	var edge *int64
	conflict := false
	var labels func(*html.Node, *[]string)
	labels = func(n *html.Node, out *[]string) {
		if label := attribute(n, "aria-label"); label != "" {
			*out = append(*out, label)
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			labels(child, out)
		}
	}
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "astro-island" && (strings.Contains(attribute(n, "component-url"), "PricingContextSelector") || strings.Contains(attribute(n, "opts"), `"PricingContextSelector"`)) {
			found := []string{}
			labels(n, &found)
			current := markdownBoundary(strings.Join(found, " | "))
			if current == nil || edge != nil && *edge != *current {
				conflict = true
			} else {
				edge = current
			}
			return
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(doc)
	if conflict {
		return nil, true
	}
	return edge, false
}

// markBandedModels makes a single-rate row the short band when its model and
// tier have a long-context row or its model page documents a price tier.
func markBandedModels(page *parsedPage) {
	long := map[string]bool{}
	for _, item := range page.rates {
		if item.rate.ContextBand == bandLong {
			long[item.identityKey+"|"+item.rate.ServiceTier] = true
		}
	}
	for i := range page.rates {
		item := &page.rates[i]
		if item.rate.VendorID != "openai" || item.rate.ContextBand != "" {
			continue
		}
		if long[item.identityKey+"|"+item.rate.ServiceTier] || documentedTier(item.identityKey) > 0 {
			item.rate.ContextBand = bandShort
		}
	}
}

func applyOpenAIBounds(page *parsedPage, edge *int64, source string, report *openAIBandReport) {
	banded, disagreements := map[string]bool{}, map[string]bool{}
	for i := range page.rates {
		item := &page.rates[i]
		r := &item.rate
		if r.VendorID != "openai" || (r.ContextBand != bandShort && r.ContextBand != bandLong) {
			continue
		}
		if source == "published_context_conflict" {
			r.ContextBand = bandUnresolved
			r.ContextMinInclusive, r.ContextMaxExclusive = nil, nil
			r.SourceLocator += ";published_context_boundaries_disagree"
			report.UnboundedRates++
			continue
		}
		if r.ContextMinInclusive == nil && r.ContextMaxExclusive == nil {
			modelEdge, modelSource := edge, source
			if tier := documentedTier(item.identityKey); tier > 0 {
				if modelEdge == nil {
					value := tier + 1
					modelEdge, modelSource = &value, "documented_limits"
				} else if *modelEdge-1 != tier {
					disagreements[fmt.Sprintf("%s:page=%d,documented=%d", item.identityKey, *modelEdge-1, tier)] = true
				}
			}
			if modelEdge == nil {
				report.UnboundedRates++
				continue
			}
			bound := *modelEdge
			if r.ContextBand == bandShort {
				r.ContextMaxExclusive = &bound
			} else {
				r.ContextMinInclusive = &bound
			}
			r.SourceLocator += fmt.Sprintf(";context_threshold=%d;threshold_source=%s", bound-1, modelSource)
		}
		banded[item.identityKey] = true
		if r.ContextBand == bandLong && r.RateSource == "" {
			report.PageLongRates++
		}
	}
	report.BandedModels = len(banded)
	for d := range disagreements {
		report.DocumentedDisagreements = append(report.DocumentedDisagreements, d)
	}
	sort.Strings(report.DocumentedDisagreements)
}

// documentedTier is the largest input OpenAI documents as billed at the
// standard rate for the exact model ID, or zero when its page states none.
func documentedTier(model string) int64 {
	limit, ok := documentedlimits.InputTokenLimit(model)
	if !ok {
		return 0
	}
	return limit.PriceTierInputTokens
}
