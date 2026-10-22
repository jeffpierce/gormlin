package pricing

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"golang.org/x/net/html"
)

// Google's Gemini API pricing page (ai.google.dev/gemini-api/docs/pricing),
// read 2026-10-21: one h2 per model whose <code> elements name the model IDs,
// then one table per service tier under an h3 (Standard, Batch, Flex,
// Priority, Contributor). Gormlin prices the "Paid Tier" column. A cell holds
// <br>-separated clauses that may carry an effective date ("through December
// 31, 2026." / "starting January 1, 2027."), a prompt-size band ("prompts <=
// 200k tokens"), or a modality ("(text / image / video)" / "(audio)").
// Storage, per-minute, per-image and per-second equivalents are not token
// prices and are skipped.
var (
	geminiModelCode = regexp.MustCompile(`^[a-z0-9][a-z0-9.\-]*$`)
	geminiThrough   = regexp.MustCompile(`(?i)\bthrough\s+([A-Z][a-z]+ [0-9]{1,2}, [0-9]{4})`)
	geminiStarting  = regexp.MustCompile(`(?i)\bstarting\s+([A-Z][a-z]+ [0-9]{1,2}, [0-9]{4})`)
	geminiBand      = regexp.MustCompile(`(?i)prompts\s*(<=|>)\s*([0-9]+)\s*k`)
	geminiModality  = regexp.MustCompile(`\(([^)]*)\)`)
)

type geminiSection struct {
	name   string
	models []string
}

func parseGeminiPage(doc *html.Node, now time.Time) (parsedPage, error) {
	page := parsedPage{currency: "USD", effectiveDate: now.UTC().Format("2006-01-02")}
	section, tier, tableIndex, recognized := geminiSection{}, "", 0, 0
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch {
			case n.Data == "div" && strings.Contains(" "+attribute(n, "class")+" ", " heading-group "):
				// The model's own heading group names its codes; codes quoted in
				// the description below belong to other models' sections.
				section, tier = headingGroupSection(n), ""
				return
			case n.Data == "h2":
				section, tier = geminiSection{}, ""
			case n.Data == "h3":
				tier, _ = seam.PricingServiceTierID("gemini", strings.ToLower(normalizeSpaces(textContent(n))))
			case n.Data == "table":
				tableIndex++
				if tier != "" && len(section.models) > 0 {
					if rates := geminiTableRates(n, section, tier, tableIndex-1, now); len(rates) > 0 {
						recognized++
						page.rates = append(page.rates, rates...)
					}
				}
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	page.rates = firstRatePerKey(page.rates)
	if recognized == 0 || len(page.rates) == 0 {
		return parsedPage{}, fmt.Errorf("gemini_pricing_tables_not_found")
	}
	return page, nil
}

func headingGroupSection(group *html.Node) geminiSection {
	section := geminiSection{}
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "h2" {
			section.name = normalizeSpaces(textContent(n))
		}
		if n.Type == html.ElementNode && n.Data == "code" {
			if code := strings.TrimSpace(textContent(n)); geminiModelCode.MatchString(code) && !containsString(section.models, code) {
				section.models = append(section.models, code)
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(group)
	return section
}

// firstRatePerKey keeps one rate per model, tier, category and prompt band:
// a model listed under two headings keeps the first published price.
func firstRatePerKey(rates []parsedRate) []parsedRate {
	seen := map[string]bool{}
	out := rates[:0]
	for _, r := range rates {
		key := strings.Join([]string{r.identityKey, r.rate.ServiceTier, r.rate.Category, r.rate.ContextBand}, "\x00")
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, r)
	}
	return out
}

func geminiTableRates(table *html.Node, section geminiSection, tier string, index int, now time.Time) []parsedRate {
	paid := 2
	var out []parsedRate
	rowIndex := 0
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "tr" {
			cells := rowCells(n)
			rowIndex++
			if len(cells) > 0 && cells[0].Data == "th" {
				for i, cell := range cells {
					if strings.Contains(strings.ToLower(textContent(cell)), "paid tier") {
						paid = i
					}
				}
				return
			}
			if len(cells) <= paid {
				return
			}
			category := geminiCategory(textContent(cells[0]))
			if category == "" {
				return
			}
			for clauseIndex, clause := range cellClauses(cells[paid]) {
				clauseCategory := category
				if category == "output" && geminiImageClause(clause) {
					clauseCategory = "image_output"
				}
				rate, ok := geminiClauseRate(clause, now, clauseCategory == "image_output")
				if !ok {
					continue
				}
				rate.VendorID, rate.ModelDisplayName, rate.ServiceTier, rate.Category, rate.Currency = "gemini", section.name, tier, clauseCategory, "USD"
				rate.SourceLocator = fmt.Sprintf("table:%d/row:%d/column:paid/clause:%d", index, rowIndex, clauseIndex)
				for _, model := range section.models {
					out = append(out, parsedRate{rate: rate, identityKey: model})
				}
			}
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(table)
	return out
}

func geminiCategory(label string) string {
	label = strings.ToLower(normalizeSpaces(label))
	switch {
	case strings.HasPrefix(label, "input price"):
		return "input"
	case strings.HasPrefix(label, "output price"):
		return "output"
	case strings.HasPrefix(label, "context caching price"):
		return "cache_read"
	}
	return ""
}

// geminiImageClause reports an output clause for image tokens only, such as
// "$120.00 (images)" on an image model's Output price row (read 2026-10-21).
func geminiImageClause(clause string) bool {
	m := geminiModality.FindStringSubmatch(clause)
	if m == nil {
		return false
	}
	modality := strings.ToLower(m[1])
	return strings.Contains(modality, "image") && !strings.Contains(modality, "text")
}

// geminiClauseRate prices one clause when it is a token price in effect at
// now: a text clause, or (images true) an image-output clause. Other audio-,
// image- or video-only clauses do not apply to a text chat.
func geminiClauseRate(clause string, now time.Time, images bool) (seam.PricingRate, bool) {
	lower := strings.ToLower(clause)
	// Token prices are bare amounts per 1M tokens; any "per ..." or "/min"
	// clause is a storage, per-image, per-second or per-minute equivalent.
	if !strings.Contains(clause, "$") || strings.Contains(lower, "storage") || strings.Contains(lower, "per ") ||
		strings.Contains(lower, "/min") || strings.HasPrefix(lower, "equivalent") || strings.HasPrefix(lower, "and ") {
		return seam.PricingRate{}, false
	}
	if m := geminiModality.FindStringSubmatch(clause); m != nil && !strings.Contains(strings.ToLower(m[1]), "text") && !images {
		return seam.PricingRate{}, false
	}
	if m := geminiThrough.FindStringSubmatch(clause); m != nil {
		until, err := time.Parse("January 2, 2006", m[1])
		if err != nil || now.UTC().After(until.Add(24*time.Hour)) {
			return seam.PricingRate{}, false
		}
	}
	if m := geminiStarting.FindStringSubmatch(clause); m != nil {
		from, err := time.Parse("January 2, 2006", m[1])
		if err != nil || now.UTC().Before(from) {
			return seam.PricingRate{}, false
		}
	}
	price, err := publishedRate(clause)
	if err != nil || price.price == nil {
		return seam.PricingRate{}, false
	}
	rate := seam.PricingRate{PricePerMillion: price.price, Available: true}
	if m := geminiBand.FindStringSubmatch(clause); m != nil {
		thousands, err := strconv.ParseInt(m[2], 10, 64)
		if err != nil {
			return seam.PricingRate{}, false
		}
		edge := thousands*1000 + 1
		if m[1] == "<=" {
			rate.ContextBand, rate.ContextMaxExclusive = "up_to_"+m[2]+"k", ptrInt64(edge)
		} else {
			rate.ContextBand, rate.ContextMinInclusive = "over_"+m[2]+"k", ptrInt64(edge)
		}
	}
	return rate, true
}

// cellClauses splits a cell at <br>, keeping each clause's text in order.
func cellClauses(cell *html.Node) []string {
	clauses, current := []string{}, []string{}
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "br" {
			clauses = append(clauses, strings.Join(current, " "))
			current = nil
			return
		}
		if n.Type == html.TextNode {
			if v := strings.TrimSpace(n.Data); v != "" {
				current = append(current, v)
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(cell)
	return append(clauses, strings.Join(current, " "))
}

func rowCells(tr *html.Node) []*html.Node {
	var cells []*html.Node
	for c := tr.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && (c.Data == "td" || c.Data == "th") {
			cells = append(cells, c)
		}
	}
	return cells
}

func containsString(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}
