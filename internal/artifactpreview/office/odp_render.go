package office

import (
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
	renderODPTextFlow(b, shape, frameStyle, styles, x, y, width)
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
