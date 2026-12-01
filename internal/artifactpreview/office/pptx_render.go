package office

import (
	"fmt"
	"strings"
)

func px(emu float64) float64 { return emu / 9525 }

func renderPPTText(b *strings.Builder, n node, x, y, width, height float64, z *archive) {
	body := n.child("txBody")
	paragraphs := body.children("p")
	if len(paragraphs) == 0 {
		return
	}
	bodyPr := body.child("bodyPr")
	anchor := bodyPr.attr("anchor")
	cursor := px(y) + 28
	if anchor == "ctr" {
		cursor = px(y) + px(height)/2
	} else if anchor == "b" {
		cursor = px(y) + px(height) - 4
	}
	for _, paragraph := range paragraphs {
		ppr := paragraph.child("pPr")
		anchorName, startX := "start", px(x)+6
		switch ppr.attr("algn") {
		case "ctr":
			anchorName, startX = "middle", px(x)+px(width)/2
		case "r":
			anchorName, startX = "end", px(x)+px(width)-6
		}
		b.WriteString(fmt.Sprintf("<text x=\"%.2f\" y=\"%.2f\" text-anchor=\"%s\" font-family=\"Arial\">", startX, cursor, anchorName))
		runs := make([]node, 0)
		for _, child := range paragraph.Kids {
			switch child.Name {
			case "r", "fld":
				runs = append(runs, child)
			case "br":
				runs = append(runs, node{Name: "r", Kids: []node{{Name: "t", Text: "\n"}}})
			}
		}
		if len(runs) == 0 {
			if t := paragraph.child("t"); t.Name != "" {
				runs = append(runs, node{Name: "r", Kids: []node{t}})
			}
		}
		indent := px(float64(atoi64(ppr.attr("marL"))))
		if ppr.child("buChar").Name != "" || ppr.child("buAutoNum").Name != "" {
			b.WriteString(fmt.Sprintf("<tspan x=\"%.2f\" y=\"%.2f\" font-size=\"16\" fill=\"#000000\">• </tspan>", startX+indent, cursor))
			indent += 14
		}
		first := true
		for _, run := range runs {
			text := nodeText(run.child("t"))
			if text == "" {
				continue
			}
			rp := run.child("rPr")
			if rp.Name == "" {
				rp = ppr.child("defRPr")
			}
			size := 24.0
			if v := atoi(rp.attr("sz")); v > 0 {
				size = float64(v) * 96 / 7200
			}
			color := pptColor(rp.child("solidFill"), z)
			if color == "" {
				color = pptDefaultTextColor(z)
			}
			bold, italic := "", ""
			if rp.attr("b") == "1" {
				bold = " font-weight=\"bold\""
			}
			if rp.attr("i") == "1" {
				italic = " font-style=\"italic\""
			}
			available := int(px(width) / (size * .55))
			if available < 1 {
				available = 1
			}
			for _, line := range wrapOfficeText(text, available) {
				dy := 0.0
				if !first {
					dy = size * 1.2
				}
				b.WriteString(fmt.Sprintf("<tspan x=\"%.2f\" dy=\"%.2f\" font-size=\"%.2f\" fill=\"%s\"%s%s>%s</tspan>", startX+indent, dy, size, color, bold, italic, esc(line)))
				cursor += dy
				first = false
			}
		}
		b.WriteString("</text>")
		cursor += 24
	}
}
