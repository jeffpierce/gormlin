package office

import (
	"fmt"
	"math"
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
			return pptColorNode(c, nil)
		}
		if c.Name == "schemeClr" {
			if len(archives) > 0 && archives[0] != nil {
				return pptColorNode(c, archives[0])
			}
			return "#000000"
		}
	}
	return ""
}

func pptColorNode(n node, z *archive) string {
	color := ""
	switch n.Name {
	case "srgbClr":
		color = pptRGB(n.attr("val"))
	case "schemeClr":
		if z != nil {
			key := n.attr("val")
			if mapped := z.colorMap[key]; mapped != "" {
				key = mapped
			}
			color = z.theme[key]
		}
	}
	if color == "" {
		return ""
	}
	r, g, b := parsePPTColor(color)
	h, s, l := rgbToHSL(r, g, b)
	for _, transform := range n.Kids {
		value, err := strconv.ParseFloat(transform.attr("val"), 64)
		if err != nil {
			continue
		}
		switch transform.Name {
		case "lumMod":
			l *= value / 100000
		case "lumOff":
			l += value / 100000
		}
		if l < 0 {
			l = 0
		} else if l > 1 {
			l = 1
		}
	}
	r, g, b = hslToRGB(h, s, l)
	return fmt.Sprintf("#%02X%02X%02X", r, g, b)
}

func pptDefaultTextColor(z *archive) string {
	color := pptColorNode(node{Name: "schemeClr", Attr: map[string]string{"val": "tx1"}}, z)
	if color == "" {
		return "#000000"
	}
	return color
}

func pptStyleReference(n node, refName string, z *archive) string {
	ref := n.child("style").child(refName)
	if ref.Name == "" {
		return ""
	}
	idx := atoi(ref.attr("idx"))
	if refName == "fillRef" && z.styleFills[idx] != "" {
		return z.styleFills[idx]
	}
	if refName == "lnRef" && z.styleLines[idx] != "" {
		return z.styleLines[idx]
	}
	return pptColor(ref, z)
}

func parsePPTColor(color string) (int, int, int) {
	var r, g, b int
	fmt.Sscanf(color, "#%02X%02X%02X", &r, &g, &b)
	return r, g, b
}

func rgbToHSL(r, g, b int) (float64, float64, float64) {
	rf, gf, bf := float64(r)/255, float64(g)/255, float64(b)/255
	max, min := math.Max(rf, math.Max(gf, bf)), math.Min(rf, math.Min(gf, bf))
	delta, l := max-min, (max+min)/2
	if delta == 0 {
		return 0, 0, l
	}
	s := delta / (1 - math.Abs(2*l-1))
	h := 0.0
	switch max {
	case rf:
		h = math.Mod((gf-bf)/delta, 6)
	case gf:
		h = (bf-rf)/delta + 2
	default:
		h = (rf-gf)/delta + 4
	}
	return h / 6, s, l
}

func hslToRGB(h, s, l float64) (int, int, int) {
	c := (1 - math.Abs(2*l-1)) * s
	x := c * (1 - math.Abs(math.Mod(h*6, 2)-1))
	m := l - c/2
	r, g, b := 0.0, 0.0, 0.0
	switch int(h * 6) {
	case 0:
		r, g = c, x
	case 1:
		r, g = x, c
	case 2:
		g, b = c, x
	case 3:
		g, b = x, c
	case 4:
		r, b = x, c
	default:
		r, b = c, x
	}
	return int(math.Round((r + m) * 255)), int(math.Round((g + m) * 255)), int(math.Round((b + m) * 255))
}
func slideNumber(s string) int {
	base := strings.TrimSuffix(s[strings.LastIndex(s, "slide")+5:], ".xml")
	n, _ := strconv.Atoi(base)
	return n
}
func atoi64(s string) int64 { n, _ := strconv.ParseInt(s, 10, 64); return n }
