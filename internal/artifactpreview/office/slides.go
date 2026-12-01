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
	b.WriteString(fmt.Sprintf("<svg xmlns=\"http://www.w3.org/2000/svg\" width=\"%.0f\" height=\"%.0f\" viewBox=\"0 0 %.0f %.0f\"><defs><marker id=\"arrow\" markerWidth=\"10\" markerHeight=\"10\" refX=\"8\" refY=\"3\" orient=\"auto\"><path d=\"M0,0 L0,6 L9,3 z\" fill=\"#333\"/></marker></defs>", px(w), px(h), px(w), px(h)))
	renderPPTLayers(&b, root, z, rels, slide, w, h, notes)
	b.WriteString("</svg>")
	return b.String()
}
func renderPPTShape(b *strings.Builder, n node, z *archive, notes *[]string) {
	pr := n.child("spPr")
	xf := pr.child("xfrm")
	if xf.attr("rot") != "" {
		unsupported(notes, "shape rotation approximated")
	}
	off, ext := xf.child("off"), xf.child("ext")
	geom := pr.child("prstGeom").attr("prst")
	isLine := geom == "line" || geom == "lineInv"
	x, y, cx, cy := float64(atoi64(off.attr("x"))), float64(atoi64(off.attr("y"))), float64(atoi64(ext.attr("cx"))), float64(atoi64(ext.attr("cy")))
	if !isLine {
		if cx <= 0 {
			cx = 1800000
		}
		if cy <= 0 {
			cy = 600000
		}
	}
	fill := pptColor(pr.child("solidFill"), z)
	if fill == "" {
		fill = pptStyleReference(n, "fillRef", z)
	}
	if fill == "" {
		fill = "none"
	}
	stroke := pptColor(pr.child("ln").child("solidFill"), z)
	if stroke == "" {
		stroke = pptStyleReference(n, "lnRef", z)
	}
	if stroke == "" {
		stroke = "none"
	}
	switch geom {
	case "ellipse", "oval":
		b.WriteString(fmt.Sprintf("<ellipse cx=\"%.2f\" cy=\"%.2f\" rx=\"%.2f\" ry=\"%.2f\" fill=\"%s\" stroke=\"%s\"/>", px(x+cx/2), px(y+cy/2), px(cx/2), px(cy/2), fill, stroke))
	case "line", "lineInv":
		x2, y2 := x+cx, y+cy
		if xf.attr("flipH") == "1" {
			x, x2 = x2, x
		}
		if xf.attr("flipV") == "1" {
			y, y2 = y2, y
		}
		markers := ""
		line := pr.child("ln")
		if end := line.child("headEnd"); end.Name != "" && end.attr("type") != "none" {
			markers += ` marker-start="url(#arrow)"`
		}
		if end := line.child("tailEnd"); end.Name != "" && end.attr("type") != "none" {
			markers += ` marker-end="url(#arrow)"`
		}
		b.WriteString(fmt.Sprintf("<line x1=\"%.2f\" y1=\"%.2f\" x2=\"%.2f\" y2=\"%.2f\" stroke=\"%s\"%s/>", px(x), px(y), px(x2), px(y2), stroke, markers))
	default:
		if geom == "" && pr.child("ln").Name == "" && pr.child("solidFill").Name == "" && n.child("style").Name == "" {
			break
		}
		rx := "0"
		if strings.Contains(geom, "roundRect") {
			rx = "100000"
		}
		b.WriteString(fmt.Sprintf("<rect x=\"%.2f\" y=\"%.2f\" width=\"%.2f\" height=\"%.2f\" rx=\"%.2f\" fill=\"%s\" stroke=\"%s\"/>", px(x), px(y), px(cx), px(cy), px(float64(atoi(rx))), fill, stroke))
	}
	renderPPTText(b, n, x, y, cx, cy, z)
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
		b.WriteString(fmt.Sprintf("<image x=\"%.2f\" y=\"%.2f\" width=\"%.2f\" height=\"%.2f\" preserveAspectRatio=\"xMidYMid meet\" href=\"data:%s;base64,%s\"/>", px(x), px(y), px(width), px(height), mime, encoded))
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
	b.WriteString(fmt.Sprintf("<rect x=\"%.2f\" y=\"%.2f\" width=\"%.2f\" height=\"%.2f\" fill=\"#eee\" stroke=\"#555\"/><text x=\"%.2f\" y=\"%.2f\" font-size=\"16\">%s</text>", px(x), px(y), px(width), px(height), px(x)+3, px(y)+20, label))
	_ = n
}
