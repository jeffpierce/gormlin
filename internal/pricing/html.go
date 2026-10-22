package pricing

import (
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

type tableDoc struct {
	node          *html.Node
	tier, heading string
	index         int
}
type htmlCell struct {
	text, href string
	attrs      map[string]string
	inherited  bool
}

func parseDocument(body []byte) (*html.Node, error) {
	return html.Parse(strings.NewReader(string(body)))
}

func attribute(node *html.Node, name string) string {
	for _, a := range node.Attr {
		if a.Key == name {
			return a.Val
		}
	}
	return ""
}

func textContent(node *html.Node) string {
	parts := []string{}
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			if v := strings.TrimSpace(n.Data); v != "" {
				parts = append(parts, v)
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(node)
	return strings.Join(parts, " ")
}

func firstElement(node *html.Node, names ...string) *html.Node {
	var walk func(*html.Node) *html.Node
	walk = func(n *html.Node) *html.Node {
		if n.Type == html.ElementNode {
			for _, name := range names {
				if n.Data == name {
					return n
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if found := walk(c); found != nil {
				return found
			}
		}
		return nil
	}
	return walk(node)
}

func documentTables(root *html.Node) []tableDoc {
	out := []tableDoc{}
	heading := ""
	index := 0
	var walk func(*html.Node, string)
	walk = func(n *html.Node, inheritedTier string) {
		tier := inheritedTier
		if n.Type == html.ElementNode && attribute(n, "data-content-switcher-pane") != "" {
			tier = attribute(n, "data-value")
		}
		if n.Type == html.ElementNode && hasAttribute(n, "data-content-switcher-root") {
			tier = attribute(n, "data-content-switcher-initial")
		}
		if n.Type == html.ElementNode && (n.Data == "h1" || n.Data == "h2" || n.Data == "h3" || n.Data == "h4" || n.Data == "h5") {
			heading = textContent(n)
		}
		if n.Type == html.ElementNode && n.Data == "table" {
			out = append(out, tableDoc{node: n, tier: tier, heading: heading, index: index})
			index++
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, tier)
		}
	}
	walk(root, "")
	return out
}

func hasAttribute(n *html.Node, name string) bool {
	for _, item := range n.Attr {
		if item.Key == name {
			return true
		}
	}
	return false
}

func tableRows(table *html.Node) [][]htmlCell {
	trs := []*html.Node{}
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "tr" {
			trs = append(trs, n)
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(table)
	spans := map[int]struct {
		cell htmlCell
		left int
	}{}
	rows := make([][]htmlCell, 0, len(trs))
	for _, tr := range trs {
		grid := make([]*htmlCell, 0, 12)
		place := func(i int, c htmlCell) {
			for len(grid) <= i {
				grid = append(grid, nil)
			}
			copyCell := c
			grid[i] = &copyCell
		}
		for col, span := range spans {
			if span.left > 0 {
				inherited := span.cell
				inherited.inherited = true
				place(col, inherited)
				span.left--
				spans[col] = span
			} else {
				delete(spans, col)
			}
		}
		for cell := tr.FirstChild; cell != nil; cell = cell.NextSibling {
			if cell.Type != html.ElementNode || (cell.Data != "th" && cell.Data != "td") {
				continue
			}
			at := 0
			for at < len(grid) && grid[at] != nil {
				at++
			}
			c := htmlCell{text: textContent(cell), attrs: map[string]string{}}
			if a := firstElement(cell, "a"); a != nil {
				c.href = attribute(a, "href")
				c.text = textContent(a)
			}
			for _, a := range cell.Attr {
				c.attrs[a.Key] = a.Val
			}
			colspan := positiveAttr(cell, "colspan", 1)
			rowspan := positiveAttr(cell, "rowspan", 1)
			for i := 0; i < colspan; i++ {
				place(at+i, c)
				if rowspan > 1 {
					spans[at+i] = struct {
						cell htmlCell
						left int
					}{c, rowspan - 1}
				}
			}
		}
		row := make([]htmlCell, len(grid))
		for i, c := range grid {
			if c != nil {
				row[i] = *c
			}
		}
		rows = append(rows, row)
	}
	return rows
}

func positiveAttr(n *html.Node, key string, def int) int {
	v := attribute(n, key)
	if v == "" {
		return def
	}
	out, err := strconv.Atoi(v)
	if err != nil || out < 1 {
		return def
	}
	return out
}
