package office

import (
	"fmt"
	"log/slog"
	"strings"
)

type pptTextRun struct {
	text, color  string
	size         float64
	bold, italic bool
}

type pptTextChunk struct {
	text string
	run  pptTextRun
}

type pptTextLine struct {
	chunks []pptTextChunk
	width  float64
	height float64
}

func px(emu float64) float64 { return emu / 9525 }

func renderPPTText(b *strings.Builder, n node, x, y, width, height float64, z *archive) {
	body := n.child("txBody")
	paragraphs := body.children("p")
	if len(paragraphs) == 0 {
		return
	}
	bodyPr := body.child("bodyPr")
	leftInset, rightInset, topInset, bottomInset := pptInsets(bodyPr)
	totalHeight := 0.0
	lineCount, maxLineHeight := 0, 0.0
	blocks := make([][]pptTextLine, 0, len(paragraphs))
	for _, p := range paragraphs {
		lines := pptParagraphLines(p, width, leftInset, rightInset, z, n)
		blocks = append(blocks, lines)
		lineCount += len(lines)
		for _, line := range lines {
			if line.height > maxLineHeight {
				maxLineHeight = line.height
			}
		}
		if len(lines) > 0 {
			totalHeight += lines[0].height + pptParagraphSpacing(p.child("pPr").child("spcBef"), lines[0].height)
			for i := 1; i < len(lines); i++ {
				totalHeight += lines[i].height
			}
			totalHeight += pptParagraphSpacing(p.child("pPr").child("spcAft"), lines[len(lines)-1].height)
		}
	}
	slog.Debug("office presentation text flow measured", "format", "pptx", "paragraph_count", len(paragraphs), "line_count", lineCount, "text_width_px", width-leftInset-rightInset, "max_line_height_px", maxLineHeight)
	contentTop := px(y) + topInset
	switch bodyPr.attr("anchor") {
	case "ctr":
		contentTop += (px(height) - topInset - bottomInset - totalHeight) / 2
	case "b":
		contentTop += px(height) - topInset - bottomInset - totalHeight
	}
	if contentTop < px(y)+topInset {
		contentTop = px(y) + topInset
	}
	cursor := contentTop
	for pi, p := range paragraphs {
		ppr := p.child("pPr")
		lines := blocks[pi]
		if len(lines) == 0 {
			continue
		}
		cursor += pptParagraphSpacing(ppr.child("spcBef"), lines[0].height)
		align, anchor := ppr.attr("algn"), "start"
		margin := px(float64(atoi64(ppr.attr("marL"))))
		indent := px(float64(atoi64(ppr.attr("indent"))))
		lineStart := px(x) + leftInset + margin + indent
		bullet := pptBullet(ppr)
		if bullet != "" {
			lineStart = px(x) + leftInset + margin
		}
		base := px(x) + leftInset
		right := px(x) + px(width) - rightInset
		if align == "ctr" {
			anchor = "middle"
			lineStart = (base + right) / 2
		} else if align == "r" || align == "just" {
			anchor = "end"
			lineStart = right - margin
		}
		b.WriteString(fmt.Sprintf("<text text-anchor=\"%s\" font-family=\"Arial\">", anchor))
		lineTop := cursor
		for _, line := range lines {
			lineY := lineTop + line.height*0.9
			if bullet != "" {
				bx := lineStart - 14
				b.WriteString(fmt.Sprintf("<tspan x=\"%.2f\" y=\"%.2f\" font-size=\"16\" fill=\"%s\">%s</tspan>", bx, lineY, pptDefaultTextColorForShape(n, z), esc(bullet)))
			}
			first := true
			for _, chunk := range line.chunks {
				r := chunk.run
				attrs := fmt.Sprintf(" font-size=\"%.2f\" fill=\"%s\"", r.size, r.color)
				if r.bold {
					attrs += " font-weight=\"bold\""
				}
				if r.italic {
					attrs += " font-style=\"italic\""
				}
				if first {
					b.WriteString(fmt.Sprintf("<tspan xml:space=\"preserve\" x=\"%.2f\" y=\"%.2f\"%s>%s</tspan>", lineStart, lineY, attrs, esc(chunk.text)))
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
		cursor += pptParagraphSpacing(ppr.child("spcAft"), lines[len(lines)-1].height)
	}
}

func pptInsets(body node) (left, right, top, bottom float64) {
	const defaultInset = 9.6
	left, right, top, bottom = defaultInset, defaultInset, defaultInset, defaultInset
	for _, item := range []struct {
		key string
		dst *float64
	}{{"lIns", &left}, {"rIns", &right}, {"tIns", &top}, {"bIns", &bottom}} {
		if raw := body.attr(item.key); raw != "" {
			*item.dst = px(float64(atoi64(raw)))
		}
	}
	return
}

func pptParagraphSpacing(n node, lineHeight float64) float64 {
	if pts := n.child("spcPts"); pts.Name != "" {
		return float64(atoi(pts.attr("val"))) * 96 / 7200
	}
	if pct := n.child("spcPct"); pct.Name != "" {
		return lineHeight * float64(atoi(pct.attr("val"))) / 100000
	}
	return 0
}

func pptBullet(ppr node) string {
	if ppr.child("buNone").Name != "" {
		return ""
	}
	if c := ppr.child("buChar"); c.Name != "" {
		if char := c.attr("char"); char != "" {
			if []rune(char)[0] < ' ' {
				return "• "
			}
			return char + " "
		}
		return "• "
	}
	if ppr.child("buAutoNum").Name != "" {
		return "1. "
	}
	return ""
}

func pptParagraphLines(p node, boxWidth float64, leftInset, rightInset float64, z *archive, shape node) []pptTextLine {
	ppr := p.child("pPr")
	available := px(boxWidth) - leftInset - rightInset - px(float64(atoi64(ppr.attr("marL"))))
	if available < 1 {
		available = 1
	}
	var runs []pptTextRun
	for _, child := range p.Kids {
		if child.Name != "r" && child.Name != "fld" {
			continue
		}
		rp := child.child("rPr")
		if rp.Name == "" {
			rp = ppr.child("defRPr")
		}
		size := 24.0
		if v := atoi(rp.attr("sz")); v > 0 {
			size = float64(v) * 96 / 7200
		}
		color := pptColor(rp.child("solidFill"), z)
		if color == "" {
			color = pptDefaultTextColorForShape(shape, z)
		}
		runs = append(runs, pptTextRun{text: nodeText(child.child("t")), size: size, color: color, bold: rp.attr("b") == "1", italic: rp.attr("i") == "1"})
	}
	if len(runs) == 0 {
		if t := p.child("t"); t.Name != "" {
			runs = append(runs, pptTextRun{text: t.Text, size: 24, color: pptDefaultTextColorForShape(shape, z)})
		}
	}
	lines := flowPPTStyledRuns(runs, available)
	if len(lines) == 0 {
		lines = []pptTextLine{{height: 24}}
	}
	return lines
}

func flowPPTStyledRuns(runs []pptTextRun, available float64) []pptTextLine {
	lines := []pptTextLine{{}}
	for _, run := range runs {
		for _, part := range splitTextParts(run.text) {
			if part == "\n" {
				lines = append(lines, pptTextLine{})
				continue
			}
			wordWidth := pptTextWidth(part, run.size)
			line := &lines[len(lines)-1]
			if strings.TrimSpace(part) != "" && line.width > 0 && line.width+wordWidth > available {
				lines = append(lines, pptTextLine{})
				line = &lines[len(lines)-1]
			}
			appendPPTChunk(line, part, run, wordWidth)
		}
	}
	for i := range lines {
		if lines[i].height == 0 {
			lines[i].height = 24
		}
	}
	for len(lines) > 1 && len(lines[len(lines)-1].chunks) == 0 {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func splitTextParts(s string) []string {
	if s == "" {
		return nil
	}
	parts := []string{}
	var b strings.Builder
	space := s[0] == ' ' || s[0] == '\t' || s[0] == '\n' || s[0] == '\r'
	flush := func() {
		if b.Len() > 0 {
			parts = append(parts, b.String())
			b.Reset()
		}
	}
	for _, r := range s {
		if r == '\n' {
			flush()
			parts = append(parts, "\n")
			space = false
			continue
		}
		isSpace := r == ' ' || r == '\t' || r == '\r'
		if b.Len() > 0 && isSpace != space {
			flush()
		}
		space = isSpace
		if r == '\t' {
			b.WriteString("    ")
		} else if r != '\r' {
			b.WriteRune(r)
		}
	}
	flush()
	return parts
}

func appendPPTChunk(line *pptTextLine, text string, run pptTextRun, width float64) {
	if text == "" {
		return
	}
	if len(line.chunks) > 0 && line.chunks[len(line.chunks)-1].run == run {
		line.chunks[len(line.chunks)-1].text += text
	} else {
		line.chunks = append(line.chunks, pptTextChunk{text: text, run: run})
	}
	line.width += width
	if h := run.size * 1.2; h > line.height {
		line.height = h
	}
}

func pptTextWidth(s string, size float64) float64 {
	w := 0.0
	for _, r := range s {
		factor := 0.55
		if r == ' ' {
			factor = 0.32
		}
		w += size * factor
	}
	return w
}

func pptDefaultTextColorForShape(shape node, z *archive) string {
	font := shape.child("style").child("fontRef")
	if font.Name != "" {
		if c := pptColor(font, z); c != "" {
			return c
		}
	}
	return pptDefaultTextColor(z)
}
