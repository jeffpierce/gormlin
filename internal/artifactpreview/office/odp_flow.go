package office

import (
	"fmt"
	"log/slog"
	"strings"
)

func renderODPTextFlow(b *strings.Builder, shape node, frameStyle, styles node, x, y, width float64) {
	base := frameStyle.child("text-properties")
	cursor := y + 20
	entries := odpParagraphs(shape, false)
	lineCount, maxLineHeight := 0, 0.0
	for _, entry := range entries {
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
		segments := odpInlineSegments(p, styles, props)
		if len(segments) == 0 {
			segments = append(segments, struct {
				text  string
				props node
			}{strings.TrimSpace(nodeText(p)), props})
		}
		runs := make([]pptTextRun, 0, len(segments))
		for _, seg := range segments {
			runColor := odpColor(seg.props.attr("color"))
			if runColor == "" {
				runColor = color
			}
			runs = append(runs, pptTextRun{
				text: seg.text, size: odpFontFromProperties(seg.props, size), color: runColor,
				bold:   bold || strings.EqualFold(seg.props.attr("font-weight"), "bold"),
				italic: italic || strings.EqualFold(seg.props.attr("font-style"), "italic"),
			})
		}
		lines := flowPPTStyledRuns(runs, width-16)
		if len(lines) == 0 {
			lines = []pptTextLine{{height: size * 1.2}}
		}
		lineCount += len(lines)
		for _, line := range lines {
			if line.height > maxLineHeight {
				maxLineHeight = line.height
			}
		}
		b.WriteString(fmt.Sprintf("<text text-anchor=\"%s\">", anchor))
		lineTop := cursor
		for _, line := range lines {
			lineY := lineTop + line.height*.9
			lineX := startX
			if entry.bullet {
				b.WriteString(fmt.Sprintf("<tspan x=\"%g\" y=\"%g\" font-size=\"%g\" fill=\"%s\">• </tspan>", lineX, lineY, size, color))
				if anchor == "start" {
					lineX += 14
				}
			}
			first := true
			for _, chunk := range line.chunks {
				r := chunk.run
				attrs := fmt.Sprintf(" font-size=\"%g\" fill=\"%s\"", r.size, r.color)
				if r.bold {
					attrs += " font-weight=\"bold\""
				}
				if r.italic {
					attrs += " font-style=\"italic\""
				}
				if first {
					b.WriteString(fmt.Sprintf("<tspan xml:space=\"preserve\" x=\"%g\" y=\"%g\"%s>%s</tspan>", lineX, lineY, attrs, esc(chunk.text)))
					first = false
				} else {
					b.WriteString(fmt.Sprintf("<tspan xml:space=\"preserve\"%s>%s</tspan>", attrs, esc(chunk.text)))
				}
			}
			lineTop += line.height
		}
		b.WriteString("</text>")
		for _, line := range lines {
			cursor += line.height
		}
		cursor += lines[len(lines)-1].height * .15
	}
	slog.Debug("office presentation text flow measured", "format", "odp", "paragraph_count", len(entries), "line_count", lineCount, "text_width_px", width-16, "max_line_height_px", maxLineHeight)
}
