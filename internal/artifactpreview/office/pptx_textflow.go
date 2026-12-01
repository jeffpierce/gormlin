package office

import (
	"strings"
)

func pptInsets(body node) (left, right, top, bottom float64) {
	const inset = 9.6
	left, right, top, bottom = inset, inset, inset, inset
	for _, v := range []struct {
		k   string
		dst *float64
	}{{"lIns", &left}, {"rIns", &right}, {"tIns", &top}, {"bIns", &bottom}} {
		if raw := body.attr(v.k); raw != "" {
			*v.dst = px(float64(atoi64(raw)))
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

func pptParagraphLines(p node, boxWidth float64, leftInset, rightInset float64, z *archive, shape, bodyPr node) []pptTextLine {
	ppr := p.child("pPr")
	available := px(boxWidth) - leftInset - rightInset - px(float64(atoi64(ppr.attr("marL"))))
	if available < 1 {
		available = 1
	}
	scale := 1.0
	if fit := bodyPr.child("normAutofit"); fit.Name != "" {
		if n := atoi(fit.attr("fontScale")); n > 0 && n < 100000 {
			scale = float64(n) / 100000
		}
	}
	var runs []pptTextRun
	for _, child := range p.Kids {
		if child.Name == "br" {
			runs = append(runs, pptTextRun{text: "\n", size: 24 * scale, color: pptDefaultTextColorForShape(shape, z)})
			continue
		}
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
		size *= scale
		color := pptColor(rp.child("solidFill"), z)
		if color == "" {
			color = pptDefaultTextColorForShape(shape, z)
		}
		runs = append(runs, pptTextRun{text: nodeText(child.child("t")), size: size, color: color, bold: rp.attr("b") == "1", italic: rp.attr("i") == "1"})
	}
	if len(runs) == 0 {
		if t := p.child("t"); t.Name != "" {
			runs = append(runs, pptTextRun{text: t.Text, size: 24 * scale, color: pptDefaultTextColorForShape(shape, z)})
		}
	}
	lines := flowPPTStyledRuns(runs, available)
	if len(lines) == 0 {
		lines = []pptTextLine{{height: 24 * scale}}
	}
	applyPPTLineSpacing(lines, ppr)
	if reduction := atoi(bodyPr.child("normAutofit").attr("lnSpcReduction")); reduction > 0 {
		factor := 1 - float64(reduction)/100000
		if factor < .1 {
			factor = .1
		}
		for i := range lines {
			lines[i].height *= factor
		}
	}
	return lines
}

func applyPPTLineSpacing(lines []pptTextLine, ppr node) {
	spacing := ppr.child("lnSpc")
	if spacing.Name == "" {
		return
	}
	pts, pct := spacing.child("spcPts"), spacing.child("spcPct")
	for i := range lines {
		if pts.Name != "" {
			lines[i].height = float64(atoi(pts.attr("val"))) * 96 / 7200
		} else if pct.Name != "" {
			lines[i].height *= float64(atoi(pct.attr("val"))) / 100000
		}
		if lines[i].height < 1 {
			lines[i].height = 1
		}
	}
}

func flowPPTStyledRuns(runs []pptTextRun, available float64) []pptTextLine {
	lines := []pptTextLine{{}}
	for _, run := range runs {
		for _, part := range splitTextParts(run.text) {
			if part == "\n" {
				lines = append(lines, pptTextLine{})
				continue
			}
			chunks := []string{part}
			if strings.TrimSpace(part) != "" && pptTextWidth(part, run.size) > available {
				chunks = splitPPTLongPart(part, run.size, available)
			}
			for _, chunk := range chunks {
				width := pptTextWidth(chunk, run.size)
				line := &lines[len(lines)-1]
				if strings.TrimSpace(chunk) != "" && line.width > 0 && line.width+width > available {
					lines = append(lines, pptTextLine{})
					line = &lines[len(lines)-1]
				}
				if strings.TrimSpace(chunk) != "" && line.width == 0 && width > available {
					width = available
				}
				appendPPTChunk(line, chunk, run, width)
			}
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

func splitPPTLongPart(part string, size, available float64) []string {
	runes := []rune(part)
	var out []string
	var b strings.Builder
	chunkWidth := 0.0
	for _, r := range runes {
		runeWidth := pptTextWidth(string(r), size)
		if b.Len() > 0 && chunkWidth+runeWidth > available {
			out = append(out, b.String())
			b.Reset()
			chunkWidth = 0
		}
		b.WriteRune(r)
		chunkWidth += runeWidth
	}
	if b.Len() > 0 {
		out = append(out, b.String())
	}
	return out
}

func splitTextParts(s string) []string {
	if s == "" {
		return nil
	}
	parts := []string{}
	var b strings.Builder
	space := false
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
		factor := .55
		if r == ' ' {
			factor = .32
		}
		w += size * factor
	}
	return w
}
