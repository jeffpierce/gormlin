package pricing

import (
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// OpenAI publishes a markdown rendition of every docs page at the page URL
// plus ".md" (the page itself says so). For the pricing page it is the only
// server-delivered copy of the long-context prices: the HTML ships the short
// rows and loads the long rows client-side behind the "Context length"
// toggle. Its banded tables have one row per model with both bands:
//
//	| Model | Short context input | Short context output | Short context cached input | Short context 30m write | ... | Long context input | ... |
//
// under "### Standard pricing data", "#### Batch", "#### Flex", ... headings,
// and the footer "Short context: ≤272K input tokens. Long context: >272K
// input tokens."
const openAIMarkdownURL = openAISourceURL + ".md"

// openAIBandCategories orders a band's prices the way every OpenAI parser
// here stores them.
var openAIBandCategories = [4]string{"input", "cache_read", "cache_write", "output"}

type openAIMarkdownRow struct {
	tier, model string
	line        int
	short, long [4]parsedPrice
}

type openAIMarkdown struct {
	rows     []openAIMarkdownRow
	boundary *int64 // first input token count billed at the long rate
}

func parseOpenAIMarkdown(body []byte) (openAIMarkdown, error) {
	var out openAIMarkdown
	lines := strings.Split(strings.ReplaceAll(string(body), "\r\n", "\n"), "\n")
	tier := ""
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		switch {
		case strings.HasPrefix(line, "#"):
			tier = markdownTier(line)
			continue
		case strings.Contains(line, "Short context:") && strings.Contains(line, "Long context:"):
			edge := markdownBoundary(line)
			if edge == nil || out.boundary != nil && *out.boundary != *edge {
				return openAIMarkdown{}, fmt.Errorf("openai_markdown_context_boundary_unrecognized")
			}
			out.boundary = edge
			continue
		case !markdownBandHeader(line):
			continue
		}
		header := markdownCells(line)
		columns, err := markdownBandColumns(header)
		if err != nil {
			return openAIMarkdown{}, err
		}
		if tier == "" {
			return openAIMarkdown{}, fmt.Errorf("openai_markdown_tier_unrecognized_line_%d", i+1)
		}
		if i+1 >= len(lines) || !strings.HasPrefix(strings.TrimSpace(lines[i+1]), "| ---") {
			return openAIMarkdown{}, fmt.Errorf("openai_markdown_table_shape_changed_line_%d", i+1)
		}
		i++
		for i+1 < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i+1]), "|") {
			i++
			row, err := markdownBandRow(markdownCells(lines[i]), len(header), columns)
			if err != nil {
				return openAIMarkdown{}, fmt.Errorf("%s_line_%d", err.Error(), i+1)
			}
			row.tier, row.line = tier, i+1
			out.rows = append(out.rows, row)
		}
	}
	if len(out.rows) == 0 {
		return openAIMarkdown{}, fmt.Errorf("openai_markdown_context_tables_not_found")
	}
	return out, nil
}

// markdownTier maps "### Standard pricing data" or "#### Flex" to a tier.
func markdownTier(line string) string {
	fields := strings.Fields(strings.TrimLeft(line, "#"))
	if len(fields) == 0 {
		return ""
	}
	tier, _ := seam.PricingServiceTierID("openai", fields[0])
	return tier
}

func markdownBoundary(line string) *int64 {
	sm, lm := openAIShortBandTooltip.FindStringSubmatch(line), openAILongBandTooltip.FindStringSubmatch(line)
	if len(sm) != 3 || len(lm) != 3 {
		return nil
	}
	short, long := openAIBoundaryValue(sm[1], sm[2]), openAIBoundaryValue(lm[1], lm[2])
	if short == nil || long == nil || *short != *long || *short == int64(^uint64(0)>>1) {
		return nil
	}
	edge := *short + 1
	return &edge
}

// markdownBandHeader reports a banded table's header row: first cell "Model"
// and a "Short context ..." column. A data row that only mentions "short
// context" (the specialised-models table has "gpt-6-cyber (short context)")
// is not one; reading it as a header failed the whole page on 2026-11-10 and
// left every long-context request unpriced.
func markdownBandHeader(line string) bool {
	if !strings.HasPrefix(line, "|") {
		return false
	}
	cells := markdownCells(line)
	if len(cells) < 2 || !strings.EqualFold(cells[0], "Model") {
		return false
	}
	for _, cell := range cells[1:] {
		if strings.HasPrefix(strings.ToLower(cell), "short context ") {
			return true
		}
	}
	return false
}

func markdownCells(line string) []string {
	parts := strings.Split(strings.Trim(strings.TrimSpace(line), "|"), "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

// markdownBandColumns locates the 30-minute-write column set for both bands
// by header name; the 12-hour write columns are not a separate usage count.
func markdownBandColumns(header []string) ([2][4]int, error) {
	var columns [2][4]int
	found := 0
	names := map[string][2]int{}
	for b, band := range []string{"short context ", "long context "} {
		for c, label := range []string{"input", "cached input", "30m write", "output"} {
			names[band+label] = [2]int{b, c}
		}
	}
	for index, cell := range header {
		if position, ok := names[strings.ToLower(cell)]; ok {
			columns[position[0]][position[1]] = index
			found++
		}
	}
	if len(header) == 0 || !strings.EqualFold(header[0], "Model") || found != 8 {
		return columns, fmt.Errorf("openai_markdown_context_columns_changed")
	}
	return columns, nil
}

func markdownBandRow(cells []string, width int, columns [2][4]int) (openAIMarkdownRow, error) {
	var row openAIMarkdownRow
	if len(cells) != width || cells[0] == "" {
		return row, fmt.Errorf("openai_markdown_row_shape_changed")
	}
	row.model = strings.Fields(cells[0])[0]
	if !openAIModelToken.MatchString(row.model) {
		return row, fmt.Errorf("openai_markdown_model_unrecognized")
	}
	for b := range columns {
		for c, index := range columns[b] {
			price, err := publishedRate(cells[index])
			if err != nil {
				return row, fmt.Errorf("openai_markdown_price_cell_unrecognized")
			}
			value := parsedPrice{price: price.price, available: price.available}
			if b == 0 {
				row.short[c] = value
			} else {
				row.long[c] = value
			}
		}
	}
	return row, nil
}
