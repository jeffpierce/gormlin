package office

import (
	"fmt"
	"strings"
)

func odpParagraphs(n node, list bool) []struct {
	n      node
	bullet bool
} {
	var out []struct {
		n      node
		bullet bool
	}
	var walk func(node, bool)
	walk = func(cur node, inList bool) {
		if cur.Name == "list-item" {
			inList = true
		}
		if cur.Name == "p" {
			out = append(out, struct {
				n      node
				bullet bool
			}{cur, inList})
			return
		}
		for _, child := range cur.Kids {
			walk(child, inList)
		}
	}
	walk(n, list)
	return out
}

func renderODPText(b *strings.Builder, shape node, frameStyle, styles node, x, y, width, height float64) {
	base := frameStyle.child("text-properties")
	cursor := y + 20
	for _, entry := range odpParagraphs(shape, false) {
		p := entry.n
		pStyle := odpStyle(styles, p.attrNS("style-name", "text"))
		if pStyle.Name == "" {
			pStyle = odpStyle(styles, p.attr("style-name"))
		}
		props := pStyle.child("text-properties")
		size := odpPropSize(props, base)
		color := odpProp(props, base, "color")
		if color == "" {
			color = "#222"
		}
		bold := strings.EqualFold(odpProp(props, base, "font-weight"), "bold")
		italic := strings.EqualFold(odpProp(props, base, "font-style"), "italic")
		align := pStyle.child("paragraph-properties").attr("text-align")
		anchor, startX := "start", x+8
		if align == "center" {
			anchor, startX = "middle", x+width/2
		}
		if align == "end" || align == "right" {
			anchor, startX = "end", x+width-8
		}
		b.WriteString(fmt.Sprintf("<text x=\"%g\" y=\"%g\" text-anchor=\"%s\">", startX, cursor, anchor))
		if entry.bullet {
			b.WriteString(fmt.Sprintf("<tspan x=\"%g\" font-size=\"%g\" fill=\"%s\">• </tspan>", startX, size, color))
		}
		segments := odpInlineSegments(p, styles, props)
		maxChars := int(width / (size * .55))
		if maxChars < 1 {
			maxChars = 1
		}
		first := true
		if len(segments) == 0 {
			segments = append(segments, struct {
				text  string
				props node
			}{strings.TrimSpace(nodeText(p)), props})
		}
		for _, seg := range segments {
			if seg.text == "" {
				continue
			}
			runSize := odpFontFromProperties(seg.props, size)
			runColor := odpColor(seg.props.attr("color"))
			if runColor == "" {
				runColor = color
			}
			runBold := bold || strings.EqualFold(seg.props.attr("font-weight"), "bold")
			runItalic := italic || strings.EqualFold(seg.props.attr("font-style"), "italic")
			weight, style := "", ""
			if runBold {
				weight = " font-weight=\"bold\""
			}
			if runItalic {
				style = " font-style=\"italic\""
			}
			for _, line := range wrapOfficeText(strings.TrimSpace(seg.text), maxChars) {
				dy := 0.0
				if !first {
					dy = runSize * 1.2
				}
				b.WriteString(fmt.Sprintf("<tspan x=\"%g\" dy=\"%g\" font-size=\"%g\" fill=\"%s\"%s%s>%s</tspan>", startX, dy, runSize, runColor, weight, style, esc(line)))
				cursor += dy
				first = false
			}
		}
		b.WriteString("</text>")
		cursor += size * 1.35
	}
}

func odpInlineSegments(n node, styles node, inherited node) []struct {
	text  string
	props node
} {
	var out []struct {
		text  string
		props node
	}
	var walk func(node, node)
	walk = func(cur node, props node) {
		if cur.Name == "span" {
			s := odpStyle(styles, cur.attrNS("style-name", "text"))
			if s.Name == "" {
				s = odpStyle(styles, cur.attr("style-name"))
			}
			if s.Name != "" && s.child("text-properties").Name != "" {
				props = s.child("text-properties")
			}
		}
		if len(cur.Content) == 0 {
			if cur.Name == "t" || cur.Name == "span" {
				out = append(out, struct {
					text  string
					props node
				}{cur.Text, props})
			}
			return
		}
		for _, part := range cur.Content {
			if part.child != nil {
				walk(*part.child, props)
			} else if part.text != "" {
				out = append(out, struct {
					text  string
					props node
				}{part.text, props})
			}
		}
	}
	walk(n, inherited)
	return out
}

func odpProp(props, fallback node, key string) string {
	if v := props.attr(key); v != "" {
		return v
	}
	return fallback.attr(key)
}
func odpPropSize(props, fallback node) float64 {
	if n := odpFontFromProperties(props, 0); n > 0 {
		return n
	}
	if n := odpFontFromProperties(fallback, 0); n > 0 {
		return n
	}
	return 20
}
func odpFontFromProperties(props node, fallback float64) float64 {
	value := props.attr("font-size")
	if validCSSMeasure(value) {
		if n := odpFontPX(value); n > 0 {
			return n
		}
	}
	return fallback
}
