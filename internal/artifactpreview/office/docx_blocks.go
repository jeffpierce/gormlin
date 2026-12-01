package office

import (
	"context"
	"fmt"
	"strings"
)

func wordTable(ctx context.Context, t node, nums map[string]numbering, styleNums map[string]string, ids map[string]int, notes *[]string) (string, error) {
	var b strings.Builder
	b.WriteString("<table>")
	rows := t.children("tr")
	for ri, r := range rows {
		if err := checkDocumentContext(ctx); err != nil {
			return "", err
		}
		b.WriteString("<tr>")
		cells := r.children("tc")
		for ci, c := range cells {
			pr := c.child("tcPr")
			if pr.child("vMerge").Name != "" && pr.child("vMerge").attr("val") != "restart" {
				continue
			}
			span := atoi(pr.child("gridSpan").attr("val"))
			if span < 1 {
				span = 1
			}
			b.WriteString("<td")
			if span > 1 {
				b.WriteString(fmt.Sprintf(" colspan=\"%d\"", span))
			}
			if pr.child("vMerge").Name != "" {
				spanRows := 1
				for j := ri + 1; j < len(rows); j++ {
					future := rows[j].children("tc")
					if ci >= len(future) || future[ci].child("tcPr").child("vMerge").Name == "" {
						break
					}
					spanRows++
				}
				if spanRows > 1 {
					b.WriteString(fmt.Sprintf(" rowspan=\"%d\"", spanRows))
				}
			}
			if fill := normalizedColor(pr.child("shd").attr("fill")); fill != "" {
				b.WriteString(" style=\"background-color:" + fill + "\"")
			}
			b.WriteString(">")
			for _, p := range c.children("p") {
				paragraph, err := wordParagraph(ctx, p, nums, styleNums, ids, notes)
				if err != nil {
					return "", err
				}
				b.WriteString(paragraph)
			}
			b.WriteString("</td>")
		}
		b.WriteString("</tr>")
	}
	b.WriteString("</table>")
	return b.String(), nil
}

func findNodes(n node, name string) []node {
	out := []node{}
	if n.Name == name {
		out = append(out, n)
	}
	for _, c := range n.Kids {
		out = append(out, findNodes(c, name)...)
	}
	return out
}
func itoa(n int) string { return fmt.Sprintf("%d", n) }
