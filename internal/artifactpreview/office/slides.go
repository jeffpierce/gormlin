package office

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"path"
	"strings"
	"time"
)

func RenderPresentation(ctx context.Context, format string, src io.Reader) (out Presentation, err error) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	inputBytes := 0
	defer func() {
		outputBytes := 0
		for _, slide := range out.Slides {
			outputBytes += len(slide)
		}
		debugRender(strings.ToLower(format), inputBytes, outputBytes, start, "presentation", err)
	}()
	data, err := io.ReadAll(io.LimitReader(src, maxArchiveBytes+1))
	if err != nil {
		return Presentation{}, previewError(ErrInvalidInput, err)
	}
	inputBytes = len(data)
	if len(data) > maxArchiveBytes {
		return Presentation{}, previewError(ErrArchiveLimit, fmt.Errorf("presentation exceeds input cap"))
	}
	if err = checkDocumentContext(ctx); err != nil {
		return Presentation{}, err
	}
	switch strings.ToLower(strings.TrimPrefix(format, ".")) {
	case "pptx":
		out, err = renderPPTX(ctx, data)
	case "odp":
		out, err = renderODP(ctx, data)
	default:
		err = previewError(ErrUnsupported, fmt.Errorf("unsupported presentation format %q", format))
	}
	return out, err
}

func renderPPTX(ctx context.Context, data []byte) (Presentation, error) {
	z, err := readArchive(ctx, bytes.NewReader(data))
	if err != nil {
		return Presentation{}, err
	}
	z.ctx = ctx
	w, h := float64(9144000), float64(5143500)
	if b := z.entries["ppt/presentation.xml"]; len(b) > 0 {
		root, e := readNode(b)
		if e != nil {
			return Presentation{}, e
		}
		s := root.child("sldSz")
		if n := atoi64(s.attr("cx")); n > 0 {
			w = float64(n)
		}
		if n := atoi64(s.attr("cy")); n > 0 {
			h = float64(n)
		}
	}
	names := pptSlideParts(z)
	out := Presentation{Width: w / 9525, Height: h / 9525, Fidelity: Approximate}
	for _, name := range names {
		if err := checkDocumentContext(ctx); err != nil {
			return Presentation{}, err
		}
		root, e := readNode(z.entries[name])
		if e != nil {
			return Presentation{}, e
		}
		rels := map[string]relationship{}
		relPath := path.Join("ppt/slides/_rels", path.Base(name)+".rels")
		if b := z.entries[relPath]; len(b) > 0 {
			rels, e = parseRelationships(b)
			if e != nil {
				return Presentation{}, e
			}
		}
		z.outputBytes = 0
		for _, previous := range out.Slides {
			z.outputBytes += len(previous)
		}
		svg := renderPPTSlide(root, w, h, z, rels, name, &out.Notes)
		if z.outputErr != nil {
			return Presentation{}, z.outputErr
		}
		total := len(svg)
		for _, previous := range out.Slides {
			total += len(previous)
		}
		if err := checkOutputSize(total); err != nil {
			return Presentation{}, err
		}
		out.Slides = append(out.Slides, svg)
		if err := checkDocumentContext(ctx); err != nil {
			return Presentation{}, err
		}
	}
	if len(out.Slides) == 0 {
		return Presentation{}, previewError(ErrArchiveInvalid, fmt.Errorf("PPTX contains no slides"))
	}
	return out, nil
}
func renderPPTSlide(root node, w, h float64, z *archive, rels map[string]relationship, slide string, notes *[]string) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("<svg xmlns=\"http://www.w3.org/2000/svg\" width=\"%.0f\" height=\"%.0f\" viewBox=\"0 0 %.0f %.0f\"><defs><marker id=\"arrow\" markerWidth=\"10\" markerHeight=\"10\" refX=\"8\" refY=\"3\" orient=\"auto\"><path d=\"M0,0 L0,6 L9,3 z\" fill=\"#333\"/></marker></defs><g transform=\"scale(0.00010498687664)\">", w/9525, h/9525, w/9525, h/9525))
	renderPPTLayers(&b, root, z, rels, slide, w, h, notes)
	b.WriteString("</g></svg>")
	return b.String()
}
func renderPPTShape(b *strings.Builder, n node, z *archive, notes *[]string) {
	pr := n.child("spPr")
	xf := pr.child("xfrm")
	if xf.attr("rot") != "" {
		unsupported(notes, "shape rotation approximated")
	}
	off, ext := xf.child("off"), xf.child("ext")
	x, y, cx, cy := float64(0), float64(0), float64(1800000), float64(600000)
	if v := atoi64(off.attr("x")); v != 0 {
		x = float64(v)
	}
	if v := atoi64(off.attr("y")); v != 0 {
		y = float64(v)
	}
	if v := atoi64(ext.attr("cx")); v > 0 {
		cx = float64(v)
	}
	if v := atoi64(ext.attr("cy")); v > 0 {
		cy = float64(v)
	}
	geom := pr.child("prstGeom").attr("prst")
	fill := pptColor(pr.child("solidFill"), z)
	if fill == "" {
		fill = "none"
	}
	stroke := pptColor(pr.child("ln").child("solidFill"), z)
	if stroke == "" {
		stroke = "none"
	}
	switch geom {
	case "ellipse", "oval":
		b.WriteString(fmt.Sprintf("<ellipse cx=\"%.0f\" cy=\"%.0f\" rx=\"%.0f\" ry=\"%.0f\" fill=\"%s\" stroke=\"%s\"/>", x+cx/2, y+cy/2, cx/2, cy/2, fill, stroke))
	case "line", "lineInv", "leftRightArrow", "rightArrow":
		b.WriteString(fmt.Sprintf("<line x1=\"%.0f\" y1=\"%.0f\" x2=\"%.0f\" y2=\"%.0f\" stroke=\"%s\" marker-end=\"url(#arrow)\"/>", x, y, x+cx, y+cy, stroke))
	default:
		if geom == "" && pr.child("ln").Name == "" && pr.child("solidFill").Name == "" {
			break
		}
		rx := "0"
		if strings.Contains(geom, "roundRect") {
			rx = "100000"
		}
		b.WriteString(fmt.Sprintf("<rect x=\"%.0f\" y=\"%.0f\" width=\"%.0f\" height=\"%.0f\" rx=\"%s\" fill=\"%s\" stroke=\"%s\"/>", x, y, cx, cy, rx, fill, stroke))
	}
	paragraphs := presentationParagraphs(z, n.child("txBody"))
	if z.outputErr != nil {
		return
	}
	text := strings.Join(paragraphs, " ")
	if text != "" {
		size := float64(18 * 12700)
		color := "#222"
		bold, italic := "", ""
		if r := findNodes(n, "rPr"); len(r) > 0 {
			if v := atoi(r[0].attr("sz")); v > 0 {
				size = float64(v) * 127
			}
			if r[0].attr("b") == "1" {
				bold = " font-weight=\"bold\""
			}
			if r[0].attr("i") == "1" {
				italic = " font-style=\"italic\""
			}
		}
		if c := findNodes(n, "srgbClr"); len(c) > 0 {
			if resolved := pptColorNode(c[0], z); resolved != "" {
				color = resolved
			}
		} else if c := findNodes(n, "schemeClr"); len(c) > 0 {
			if resolved := pptColorNode(c[0], z); resolved != "" {
				color = resolved
			}
		}
		align := "start"
		textX := x + 60000
		if p := findNodes(n, "pPr"); len(p) > 0 && p[0].attr("algn") == "ctr" {
			align = "middle"
			textX = x + cx/2
		} else if len(p) > 0 && p[0].attr("algn") == "r" {
			align = "end"
			textX = x + cx - 60000
		}
		b.WriteString(fmt.Sprintf("<text x=\"%.0f\" y=\"%.0f\" font-family=\"Arial\" font-size=\"%.0f\" fill=\"%s\" text-anchor=\"%s\"%s%s>", textX, y+size+40000, size, color, align, bold, italic))
		maxChars := int(cx / (size * .55))
		if maxChars < 1 {
			maxChars = 1
		}
		for pi, line := range paragraphs {
			wrapped := wrapOfficeText(line, maxChars)
			for wi, piece := range wrapped {
				dy := 0
				if pi > 0 || wi > 0 {
					dy = int(size * 1.2)
				}
				b.WriteString(fmt.Sprintf("<tspan x=\"%.0f\" dy=\"%d\">%s</tspan>", textX, dy, esc(piece)))
			}
		}
		b.WriteString("</text>")
	}
}
func renderPPTPicture(b *strings.Builder, n node, z *archive, rels map[string]relationship, slide string, notes *[]string) {
	x, y, width, height := pptShapeBox(n)
	for _, blip := range findNodes(n, "blip") {
		rel, ok := rels[blip.attr("embed")]
		if !ok || rel.Mode == "External" {
			if ok {
				unsupported(notes, "external presentation picture omitted")
			}
			continue
		}
		part := resolvePart(slide, rel.Target)
		data, ok := z.entries[part]
		if !ok {
			continue
		}
		if !reserveSVGImage(z, b.Len(), len(data)) {
			return
		}
		mime := imageMedia(part)
		encoded := base64.StdEncoding.EncodeToString(data)
		b.WriteString(fmt.Sprintf("<image x=\"%.0f\" y=\"%.0f\" width=\"%.0f\" height=\"%.0f\" preserveAspectRatio=\"xMidYMid meet\" href=\"data:%s;base64,%s\"/>", x, y, width, height, mime, encoded))
		return
	}
	unsupported(notes, "unresolved presentation picture")
}

func reserveSVGImage(z *archive, current, rawBytes int) bool {
	encoded := base64.StdEncoding.EncodedLen(rawBytes)
	if z.outputBytes+current+encoded > maxOutputBytes {
		z.outputErr = previewError(ErrOutputLimit, fmt.Errorf("SVG image would exceed %d rendered bytes", maxOutputBytes))
		return false
	}
	return true
}
func renderPPTPlaceholder(b *strings.Builder, n node, label string, notes *[]string) {
	unsupported(notes, label+" placeholder")
	x, y, width, height := pptShapeBox(n)
	b.WriteString(fmt.Sprintf("<rect x=\"%.0f\" y=\"%.0f\" width=\"%.0f\" height=\"%.0f\" fill=\"#eee\" stroke=\"#555\"/><text x=\"%.0f\" y=\"%.0f\" font-size=\"160000\">%s</text>", x, y, width, height, x+30000, y+200000, label))
	_ = n
}
