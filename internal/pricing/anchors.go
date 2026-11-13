package pricing

import (
	"sort"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

// scanAnchors reports which structural anchors the parsers rely on are present
// in a fetched page. It is called only after a parse failure, and emits counts
// and anchor names only so the next page redesign is visible in the log
// without reading the page body.
func scanAnchors(vendor string, body []byte) []any {
	out := []any{"doc_bytes", len(body)}
	doc, err := parseDocument(body)
	if err != nil {
		return append(out, "anchor_html_parse", "failed")
	}
	tables := documentTables(doc)
	out = append(out, "table_count", len(tables))
	islands := map[string]int{}
	countIslands(doc, islands)
	names := make([]string, 0, len(islands))
	for name := range islands {
		names = append(names, name)
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, name := range names {
		parts = append(parts, name+"="+strconv.Itoa(islands[name]))
	}
	out = append(out, "island_components", strings.Join(parts, ","))
	switch vendor {
	case "openai":
		out = append(out, openAIAnchors(doc, tables, islands)...)
	case "anthropic":
		out = append(out, anthropicAnchors(tables)...)
	}
	return out
}

func countIslands(n *html.Node, into map[string]int) {
	if n.Type == html.ElementNode && n.Data == "astro-island" {
		into[attribute(n, "component-export")]++
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		countIslands(c, into)
	}
}

func openAIAnchors(doc *html.Node, tables []tableDoc, islands map[string]int) []any {
	contextTables, badRows := 0, 0
	for _, table := range tables {
		rows := tableRows(table.node)
		if openAIContextTable(rows) {
			contextTables++
			for _, row := range rows[2:] {
				if len(row) != 9 {
					badRows++
				}
			}
		}
	}
	rowCount, rejected, unlabeled := 0, 0, 0
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "astro-island" && attribute(n, "component-export") == "TextTokenPricingTables" {
			props, err := decodeIslandProps(attribute(n, "props"))
			if err != nil {
				rejected++
			} else if rows, ok := astroArray(props["rows"]); !ok {
				rejected++
			} else {
				for _, entry := range rows {
					cells, ok := astroArray(entry)
					rowCount++
					if !ok || len(cells) < 4 || len(cells) > 5 {
						rejected++
					} else if strings.TrimSpace(astroRowLabel(cells[0])) == "" {
						unlabeled++
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return []any{"anchor_html_context_tables", contextTables, "html_rows_rejected_shape", badRows,
		"anchor_text_token_islands", islands["TextTokenPricingTables"], "island_candidate_rows", rowCount,
		"island_rows_rejected_shape", rejected, "island_rows_label_unrecognized", unlabeled, "anchor_grouped_islands", islands["GroupedPricingTable"]}
}

func anthropicAnchors(tables []tableDoc) []any {
	headingTables, headerTables, candidate, rejected := 0, 0, 0, 0
	for _, table := range tables {
		if _, ok := anthropicTier(table.heading); !ok {
			continue
		}
		headingTables++
		rows := tableRows(table.node)
		header := anthropicHeader(rows)
		if header < 0 {
			continue
		}
		headerTables++
		for _, row := range rows[header+1:] {
			candidate++
			if len(row) < 3 || row[0].text == "" || row[0].attrs["colspan"] != "" {
				rejected++
			}
		}
	}
	return []any{"anchor_tier_heading_tables", headingTables, "anchor_input_output_header_tables", headerTables,
		"candidate_rows", candidate, "rows_rejected_shape", rejected}
}
