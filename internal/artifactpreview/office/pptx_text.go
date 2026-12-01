package office

import (
	"strconv"
	"strings"
)

func presentationParagraphs(z *archive, n node) []string {
	parts := []string{}
	for _, p := range n.children("p") {
		if z.ctx != nil {
			if err := checkDocumentContext(z.ctx); err != nil {
				z.outputErr = err
				return parts
			}
		}
		s, err := nodeTextContext(z.ctx, p)
		if err != nil {
			z.outputErr = err
			return parts
		}
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if p.child("pPr").child("buChar").Name != "" {
			s = "• " + s
		}
		parts = append(parts, s)
	}
	if len(parts) == 0 {
		if s := strings.TrimSpace(nodeText(n)); s != "" {
			return []string{s}
		}
	}
	return parts
}
func wrapOfficeText(s string, width int) []string {
	words := strings.Fields(s)
	if len(words) == 0 {
		return []string{""}
	}
	lines := []string{}
	line := ""
	for _, word := range words {
		if len([]rune(line))+len([]rune(word))+1 > width && line != "" {
			lines = append(lines, line)
			line = word
		} else if line == "" {
			line = word
		} else {
			line += " " + word
		}
	}
	if line != "" {
		lines = append(lines, line)
	}
	return lines
}
func pptColor(n node, archives ...*archive) string {
	for _, c := range n.Kids {
		if c.Name == "srgbClr" {
			if safe := pptRGB(c.attr("val")); safe != "" {
				return safe
			}
		}
		if c.Name == "schemeClr" {
			if len(archives) > 0 && archives[0] != nil {
				if color := archives[0].theme[c.attr("val")]; color != "" {
					return color
				}
			}
			return "#000000"
		}
	}
	return ""
}
func slideNumber(s string) int {
	base := strings.TrimSuffix(s[strings.LastIndex(s, "slide")+5:], ".xml")
	n, _ := strconv.Atoi(base)
	return n
}
func atoi64(s string) int64 { n, _ := strconv.ParseInt(s, 10, 64); return n }
