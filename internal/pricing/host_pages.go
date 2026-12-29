package pricing

import (
	"context"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The published price pages of OpenAI-compatible hosts, recognized by their
// API address (compatdialect.PublishedPriceVendor). Each is the vendor's own
// markdown page, read by exact table headers: a page that no longer fits fails
// the refresh, and the prices read last stay in use with their date. No price
// comes from anyone but the vendor.
type hostPage struct {
	name, url string
	// linked names the vendor's other documents the prices need, given the page.
	linked func(page string) []string
	parse  func(page string, linked map[string]string, out *hostRates) error
}

var hostPages = map[string]hostPage{
	seam.PricingSourceDeepSeek: {name: "DeepSeek", url: "https://api-docs.deepseek.com/quick_start/pricing.md", parse: parseDeepSeek},
	seam.PricingSourceMistral:  {name: "Mistral", url: "https://docs.mistral.ai/inference/pricing.md", linked: mistralLinked, parse: parseMistral},
	seam.PricingSourceXAI:      {name: "xAI", url: "https://docs.grok.com/developers/pricing.md", parse: parseXAI},
	seam.PricingSourceGroq:     {name: "Groq", url: "https://console.groq.com/docs/models.md", linked: groqLinked, parse: parseGroq},
	seam.PricingSourceTogether: {name: "Together AI", url: "https://docs.together.ai/docs/serverless/models.md", linked: togetherLinked, parse: parseTogether},
}

const (
	mistralCachingURL   = "https://docs.mistral.ai/inference/conversations/advanced/prompt-caching.md"
	groqCachingURL      = "https://console.groq.com/docs/prompt-caching.md"
	togetherOverviewURL = "https://docs.together.ai/docs/serverless/overview.md"
	// maxLinkedDocuments bounds one refresh; Mistral links the most, 15.
	maxLinkedDocuments = 64
)

// publishedHostVendor says whether vendor is an OpenAI-compatible host priced
// from its published page.
func publishedHostVendor(vendor string) bool {
	_, ok := hostPages[vendor]
	return ok || vendor == seam.PricingSourceFireworks
}

// fetchLinked reads the documents the vendor's page links its prices to. One
// that cannot be read fails the refresh: part of the prices is no price list.
func (s *Store) fetchLinked(ctx context.Context, vendor string, page []byte) (map[string]string, error) {
	host, ok := hostPages[vendor]
	if !ok || host.linked == nil {
		return nil, nil
	}
	urls := host.linked(hostText(page))
	if len(urls) > maxLinkedDocuments {
		return nil, fmt.Errorf("source_links_exceed_limit_%d", maxLinkedDocuments)
	}
	docs := make(map[string]string, len(urls))
	for _, url := range urls {
		body, _, err := fetchDocument(ctx, s.client, url, "text/markdown")
		if err != nil {
			return nil, fmt.Errorf("%w: %s", err, url)
		}
		docs[url] = hostText(body)
	}
	return docs, nil
}

func hostText(body []byte) string { return strings.ReplaceAll(string(body), "\r\n", "\n") }

func parseHostPage(vendor string, body []byte, linked map[string]string, now time.Time) (parsedPage, error) {
	out := hostRates{vendor: vendor, seen: map[string]bool{}}
	if err := hostPages[vendor].parse(hostText(body), linked, &out); err != nil {
		return parsedPage{}, err
	}
	if len(out.rates) == 0 {
		return parsedPage{}, fmt.Errorf("%s_prices_not_found", vendor)
	}
	return parsedPage{currency: "USD", effectiveDate: now.UTC().Format("2006-01-02"), rates: out.rates, rules: out.rules}, nil
}

// hostRates collects one refresh's rows and the vendor's rules they rest on.
type hostRates struct {
	vendor string
	rates  []parsedRate
	rules  []seam.PricingRule
	seen   map[string]bool
}

func (h *hostRates) add(rate seam.PricingRate) error {
	key := strings.Join([]string{rate.VendorModelID, rate.RatePeriod, rate.ContextBand, rate.Category}, "\x00")
	if h.seen[key] {
		return fmt.Errorf("%s_duplicate_rate_%s_%s", h.vendor, rate.VendorModelID, rate.Category)
	}
	h.seen[key] = true
	rate.VendorID, rate.ModelDisplayName, rate.ServiceTier = h.vendor, rate.VendorModelID, "standard"
	rate.Currency, rate.Available, rate.RateSource = "USD", true, rateSourceMarkdown
	h.rates = append(h.rates, parsedRate{rate: rate, identityKey: rate.VendorModelID})
	return nil
}

var markdownLink = regexp.MustCompile(`\[([^\]]+)\]\([^)]*\)`)

// rule keeps the vendor's sentence a price or a count rests on, when the
// document still holds it. Without it nothing is concluded from it.
func (h *hostRates) rule(name string, sentence *regexp.Regexp, url string, linked map[string]string) bool {
	found := sentence.FindString(linked[url])
	if found == "" {
		return false
	}
	text := markdownLink.ReplaceAllString(strings.ReplaceAll(found, "`", ""), "$1")
	h.rules = append(h.rules, seam.PricingRule{Name: name, Text: text, SourceURL: url})
	return true
}

func hostPrice(cell string) (*string, error) {
	price, err := publishedRate(cell)
	if err != nil {
		return nil, err
	}
	if !price.available {
		return nil, fmt.Errorf("price_cell_empty")
	}
	return price.price, nil
}

func tableWithHeader(text string, header ...string) *markdownTable {
	for _, table := range markdownTables(text) {
		if slices.Equal(table.header, header) {
			return &table
		}
	}
	return nil
}

func markdownLine(line int) string { return fmt.Sprintf("markdown:line:%d", line) }

// DeepSeek: one column per model, a row per category and period.
var (
	deepSeekHours = regexp.MustCompile(`Off-peak rates are half of the peak rates\. Peak hours are ((?:\d\d:\d\d - \d\d:\d\d(?:, | and )?)+) UTC, Monday through Friday, excluding Chinese public holidays\. All other hours are off-peak`)
	// Names it still accepts and bills as deepseek-flash.
	deepSeekLegacy     = regexp.MustCompile("The legacy names ((?:`[^`]+`(?:, | and )?)+) are still accepted[^\n]*billed at the Flash price")
	clockRange         = regexp.MustCompile(`(\d\d):(\d\d) - (\d\d):(\d\d)`)
	codeSpan           = regexp.MustCompile("`([^`]+)`")
	footnote           = regexp.MustCompile(`\(\d+\)$`)
	deepSeekCategories = map[string]string{"1M INPUT TOKENS / (CACHE HIT)": "cache_read", "1M INPUT TOKENS / (CACHE MISS)": "input", "1M OUTPUT TOKENS": "output"}
	deepSeekPeriods    = map[string]string{"OFF-PEAK": periodOffPeak, "PEAK": "peak"}
)

const periodOffPeak = "off_peak"

func parseDeepSeek(page string, _ map[string]string, out *hostRates) error {
	sentence := deepSeekHours.FindStringSubmatch(page)
	if sentence == nil {
		return fmt.Errorf("deepseek_peak_hours_unrecognized")
	}
	var hours []seam.PricingPeakHours
	for _, m := range clockRange.FindAllStringSubmatch(sentence[1], -1) {
		start, end := clockMinute(m[1], m[2]), clockMinute(m[3], m[4])
		if start >= end || end > 24*60 {
			return fmt.Errorf("deepseek_peak_hours_unrecognized")
		}
		hours = append(hours, seam.PricingPeakHours{StartMinuteUTC: start, EndMinuteUTC: end})
	}
	var legacy []string
	if m := deepSeekLegacy.FindStringSubmatch(page); m != nil {
		for _, name := range codeSpan.FindAllStringSubmatch(m[1], -1) {
			legacy = append(legacy, name[1])
		}
	}
	for _, table := range markdownTables(page) {
		if len(table.header) < 4 || table.header[0] != "MODEL" {
			continue
		}
		for r, row := range table.rows {
			if len(row) != len(table.header) || !strings.HasPrefix(row[0], "PRICING") {
				continue
			}
			category, period := deepSeekCategories[row[1]], deepSeekPeriods[row[2]]
			if category == "" || period == "" {
				return fmt.Errorf("deepseek_price_row_unrecognized_line_%d", table.lines[r])
			}
			for c := 3; c < len(row); c++ {
				price, err := hostPrice(row[c])
				if err != nil {
					return fmt.Errorf("deepseek_price_cell_unrecognized_line_%d", table.lines[r])
				}
				models := []string{footnote.ReplaceAllString(table.header[c], "")}
				if models[0] == "deepseek-flash" {
					models = append(models, legacy...)
				}
				for _, model := range models {
					if err := out.add(seam.PricingRate{VendorModelID: model, Category: category, PricePerMillion: price, RatePeriod: period,
						WeekdayPeakHours: hours, SourceLocator: markdownLine(table.lines[r])}); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

func clockMinute(hour, minute string) int {
	h, _ := strconv.Atoi(hour) // two digits by clockRange
	m, _ := strconv.Atoi(minute)
	return h*60 + m
}

// xAI: one row per model, or two where a long request costs more.
var (
	xaiHeader  = []string{"Model", "Context", "Input / 1M tokens", "Cached input / 1M tokens", "Output / 1M tokens"}
	xaiModel   = regexp.MustCompile(`^([a-z0-9][a-z0-9.-]*)(?: \((<|≥) (\d+)k prompt tokens\))?$`)
	xaiPhrases = []string{"All prices are in USD", "billed at the higher rate for all tokens in the request"}
)

func parseXAI(page string, _ map[string]string, out *hostRates) error {
	for _, phrase := range xaiPhrases {
		if !strings.Contains(page, phrase) {
			return fmt.Errorf("xai_units_unrecognized")
		}
	}
	table := tableWithHeader(page, xaiHeader...)
	if table == nil {
		return fmt.Errorf("xai_pricing_table_not_found")
	}
	for r, row := range table.rows {
		if len(row) != len(xaiHeader) {
			return fmt.Errorf("xai_row_shape_unrecognized_line_%d", table.lines[r])
		}
		m := xaiModel.FindStringSubmatch(strings.ReplaceAll(row[0], `\<`, "<"))
		if m == nil {
			return fmt.Errorf("xai_model_cell_unrecognized_line_%d", table.lines[r])
		}
		rate := seam.PricingRate{VendorModelID: m[1], SourceLocator: markdownLine(table.lines[r])}
		if m[2] != "" {
			thousands, err := strconv.ParseInt(m[3], 10, 32)
			if err != nil {
				return fmt.Errorf("xai_model_cell_unrecognized_line_%d", table.lines[r])
			}
			if m[2] == "<" {
				rate.ContextBand, rate.ContextMaxExclusive = bandShort, intPtr(thousands*1000)
			} else {
				rate.ContextBand, rate.ContextMinInclusive = bandLong, intPtr(thousands*1000)
			}
		}
		for c, category := range []string{"input", "cache_read", "output"} {
			price, err := hostPrice(row[2+c])
			if err != nil {
				return fmt.Errorf("xai_price_cell_unrecognized_line_%d", table.lines[r])
			}
			rate.Category, rate.PricePerMillion = category, price
			if err := out.add(rate); err != nil {
				return err
			}
		}
	}
	return nil
}

// Mistral: the price page lists the models, each model's page its API names
// and its prices by unit. Only prices per million tokens are read.
var (
	mistralModelLink = regexp.MustCompile(`^\[[^\]]+\]\((/models/[a-z0-9-]+\.md)\)$`)
	mistralNames     = regexp.MustCompile("(?m)^- \\*\\*(?:API model IDs|Aliases):\\*\\* (.+)$")
	mistralTenth     = regexp.MustCompile(`Cached prompt tokens are billed at 10% of the model.s standard input token price, unless the \[pricing page\]\([^)]*\) lists a different cached input price for that model\.`)
	mistralOmitted   = regexp.MustCompile("If the API doesn.t serve tokens from cache, `cached_tokens` is `0` or omitted\\.")
	mistralCategory  = map[string]string{"Input": "input", "Cached input": "cache_read", "Cached": "cache_read", "Output": "output"}
)

const mistralTokenUnit = "/M Tokens"

func mistralModelPages(page string) []string {
	var urls []string
	for _, table := range markdownTables(page) {
		for _, row := range table.rows {
			m := mistralModelLink.FindStringSubmatch(row[0])
			if m != nil && strings.Contains(strings.Join(row, " "), mistralTokenUnit) {
				urls = append(urls, "https://docs.mistral.ai"+m[1])
			}
		}
	}
	return urls
}

func mistralLinked(page string) []string { return append(mistralModelPages(page), mistralCachingURL) }

func parseMistral(page string, linked map[string]string, out *hostRates) error {
	tenth := out.rule("cached_input_costs_a_tenth", mistralTenth, mistralCachingURL, linked)
	out.rule(seam.PricingRuleNoCacheCount, mistralOmitted, mistralCachingURL, linked)
	for _, url := range mistralModelPages(page) {
		doc := linked[url]
		names := map[string]bool{}
		for _, line := range mistralNames.FindAllStringSubmatch(doc, -1) {
			for _, name := range codeSpan.FindAllStringSubmatch(line[1], -1) {
				names[name[1]] = true
			}
		}
		if len(names) == 0 {
			continue // retired from the API: the page has no name to ask for it by
		}
		table := tableWithHeader(doc, "Type", "USD", "EUR", "Unit")
		if table == nil {
			return fmt.Errorf("mistral_model_prices_not_found: %s", url)
		}
		rates := map[string]seam.PricingRate{}
		for r, row := range table.rows {
			if len(row) != 4 {
				return fmt.Errorf("mistral_row_shape_unrecognized_line_%d: %s", table.lines[r], url)
			}
			if row[3] != mistralTokenUnit {
				continue
			}
			category := mistralCategory[row[0]]
			price, err := hostPrice(row[1])
			if _, twice := rates[category]; err != nil || category == "" || twice {
				return fmt.Errorf("mistral_price_row_unrecognized_line_%d: %s", table.lines[r], url)
			}
			rates[category] = seam.PricingRate{Category: category, PricePerMillion: price, SourceLocator: markdownLine(table.lines[r]), RateSourceURL: url}
		}
		if _, stated := rates["cache_read"]; !stated && tenth && rates["input"].PricePerMillion != nil {
			rates["cache_read"] = seam.PricingRate{Category: "cache_read", PricePerMillion: tenthOf(*rates["input"].PricePerMillion),
				SourceLocator: "10% of the input price", RateSourceURL: mistralCachingURL}
		}
		for _, name := range sortedKeys(names) {
			for _, category := range []string{"input", "cache_read", "output"} {
				rate, ok := rates[category]
				if !ok {
					continue
				}
				rate.VendorModelID = name
				if err := out.add(rate); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func tenthOf(price string) *string {
	value, _ := new(big.Rat).SetString(price) // a decimal by publishedMoney
	text := strings.TrimRight(value.Quo(value, big.NewRat(10, 1)).FloatString(12), "0")
	return stringPtr(strings.TrimSuffix(text, "."))
}

// Groq: the model list states input and output, each model's page the price
// for cached input too. Only the models it names have a cache.
var (
	groqModelLink = regexp.MustCompile(`\]\(/docs/model/([A-Za-z0-9._/-]+)\)`)
	groqPriceCell = regexp.MustCompile(`^(\$[0-9.]+) input(\$[0-9.]+) output$`)
	groqPerDollar = regexp.MustCompile(`^[0-9.,]+[KMB]? / \$1$`)
	groqCaching   = regexp.MustCompile(`Prompt caching is currently only supported for the following models`)
)

type groqRow struct {
	model, url, input, output string
	line                      int
}

// groqRows are the models with a price per million tokens; the others are
// billed by the hour, by the character or by contract.
func groqRows(page string) []groqRow {
	var rows []groqRow
	for _, table := range markdownTables(page) {
		column := slices.Index(table.header, "PRICE PER 1M TOKENS")
		if column < 0 || table.header[0] != "MODEL ID" {
			continue
		}
		for r, row := range table.rows {
			if len(row) != len(table.header) {
				continue
			}
			model, price := groqModelLink.FindStringSubmatch(row[0]), groqPriceCell.FindStringSubmatch(row[column])
			if model == nil || price == nil || !strings.HasSuffix(row[0], model[1]) {
				continue
			}
			rows = append(rows, groqRow{model: model[1], url: "https://console.groq.com/docs/model/" + model[1] + ".md",
				input: price[1], output: price[2], line: table.lines[r]})
		}
	}
	return rows
}

func groqLinked(page string) []string {
	urls := []string{groqCachingURL}
	for _, row := range groqRows(page) {
		urls = append(urls, row.url)
	}
	return urls
}

func parseGroq(page string, linked map[string]string, out *hostRates) error {
	onlyNamed := out.rule("models_without_a_cached_price_have_no_cache", groqCaching, groqCachingURL, linked)
	for _, row := range groqRows(page) {
		prices, err := groqModelPrices(linked[row.url])
		if err != nil {
			return fmt.Errorf("%w: %s", err, row.url)
		}
		if prices["Input"] != row.input || prices["Output"] != row.output {
			return fmt.Errorf("groq_prices_disagree: %s", row.url)
		}
		cached, stated := prices["Cached Input"]
		if !stated && onlyNamed && !strings.Contains(linked[groqCachingURL], "| "+row.model+" ") {
			cached, stated = row.input, true
		}
		for _, stat := range []struct {
			category, price string
			known           bool
		}{{"input", row.input, true}, {"cache_read", cached, stated}, {"output", row.output, true}} {
			if !stat.known {
				continue
			}
			price, err := hostPrice(stat.price)
			if err != nil {
				return fmt.Errorf("groq_price_cell_unrecognized_line_%d", row.line)
			}
			rate := seam.PricingRate{VendorModelID: row.model, Category: stat.category, PricePerMillion: price, SourceLocator: markdownLine(row.line)}
			if stat.category == "cache_read" {
				rate.SourceLocator, rate.RateSourceURL = "PRICING", row.url
			}
			if err := out.add(rate); err != nil {
				return err
			}
		}
	}
	return nil
}

// groqModelPrices reads the PRICING section of a model's page: a label, its
// price and the tokens one dollar buys, line by line up to the next rule.
func groqModelPrices(doc string) (map[string]string, error) {
	_, section, found := strings.Cut(doc, "### PRICING\n")
	section, _, ended := strings.Cut(section, "\n---")
	lines := strings.FieldsFunc(section, func(r rune) bool { return r == '\n' })
	if !found || !ended || len(lines) == 0 || len(lines)%3 != 0 {
		return nil, fmt.Errorf("groq_model_prices_unrecognized")
	}
	prices := map[string]string{}
	for i := 0; i < len(lines); i += 3 {
		if !slices.Contains([]string{"Input", "Cached Input", "Output"}, lines[i]) || !groqPerDollar.MatchString(lines[i+2]) {
			return nil, fmt.Errorf("groq_model_prices_unrecognized")
		}
		prices[lines[i]] = lines[i+1]
	}
	return prices, nil
}

// Together AI: one table of chat models by API name.
var togetherStandard = regexp.MustCompile(`Models without a cached price bill all input tokens at the standard rate\.`)

func togetherLinked(string) []string { return []string{togetherOverviewURL} }

func parseTogether(page string, linked map[string]string, out *hostRates) error {
	standard := out.rule("no_cached_price_means_the_input_price", togetherStandard, togetherOverviewURL, linked)
	for _, table := range markdownTables(page) {
		if table.heading != "Chat models" {
			continue
		}
		model, input := slices.Index(table.header, "API model string"), slices.Index(table.header, "Input pricing (per 1M tokens)")
		cached, output := slices.Index(table.header, "Cached input pricing (per 1M tokens)"), slices.Index(table.header, "Output pricing (per 1M tokens)")
		if model < 0 || input < 0 || cached < 0 || output < 0 {
			return fmt.Errorf("together_columns_unrecognized_line_%d", table.line)
		}
		for r, row := range table.rows {
			if len(row) != len(table.header) || row[model] == "" {
				return fmt.Errorf("together_row_shape_unrecognized_line_%d", table.lines[r])
			}
			if row[cached] == "-" && standard {
				row[cached] = row[input]
			}
			for _, stat := range []struct{ category, cell string }{{"input", row[input]}, {"cache_read", row[cached]}, {"output", row[output]}} {
				if stat.cell == "-" && stat.category == "cache_read" {
					continue
				}
				price, err := hostPrice(stat.cell)
				if stat.cell == "Free" {
					price, err = stringPtr("0"), nil
				}
				if err != nil {
					return fmt.Errorf("together_price_cell_unrecognized_line_%d", table.lines[r])
				}
				if err := out.add(seam.PricingRate{VendorModelID: row[model], Category: stat.category, PricePerMillion: price,
					SourceLocator: markdownLine(table.lines[r])}); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
