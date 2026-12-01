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
		lines := pptParagraphLines(p, width, leftInset, rightInset, z, n, bodyPr)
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
	numbering := map[int]int{}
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
		bullet := pptBulletText(ppr, numbering)
		bulletX := lineStart - 14
		if bullet != "" {
			lineStart = px(x) + leftInset + margin
			bulletX = px(x) + leftInset + margin + indent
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
		for li, line := range lines {
			lineY := lineTop + line.height*0.9
			if li == 0 && bullet != "" {
				bsize := pptBulletSize(ppr, lines[0], bodyPr)
				b.WriteString(fmt.Sprintf("<tspan x=\"%.2f\" y=\"%.2f\" font-size=\"%.2f\" fill=\"%s\">%s</tspan>", bulletX, lineY, bsize, pptDefaultTextColorForShape(n, z), esc(bullet)))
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

func pptDefaultTextColorForShape(shape node, z *archive) string {
	font := shape.child("style").child("fontRef")
	if font.Name != "" {
		if c := pptColor(font, z); c != "" {
			return c
		}
	}
	return pptDefaultTextColor(z)
}
