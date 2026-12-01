package office

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
)

func RenderPresentation(ctx context.Context, format string, src io.Reader) (Presentation, error) {
	start := time.Now()
	data, err := io.ReadAll(io.LimitReader(src, maxArchiveBytes+1))
	if err != nil {
		return Presentation{}, previewError(ErrInvalidInput, err)
	}
	if len(data) > maxArchiveBytes {
		return Presentation{}, previewError(ErrArchiveLimit, fmt.Errorf("presentation exceeds input cap"))
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var out Presentation
	switch strings.ToLower(strings.TrimPrefix(format, ".")) {
	case "pptx":
		out, err = renderPPTX(ctx, data)
	case "odp":
		out, err = renderODP(ctx, data)
	default:
		err = previewError(ErrUnsupported, fmt.Errorf("unsupported presentation format %q", format))
	}
	debugRender(strings.ToLower(format), len(data), start, "presentation", err)
	return out, err
}

func renderPPTX(ctx context.Context, data []byte) (Presentation, error) {
	z, err := readArchive(ctx, strings.NewReader(string(data)))
	if err != nil {
		return Presentation{}, err
	}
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
	names := []string{}
	for n := range z.entries {
		if strings.HasPrefix(n, "ppt/slides/slide") && strings.HasSuffix(n, ".xml") {
			names = append(names, n)
		}
	}
	sort.Slice(names, func(i, j int) bool { return slideNumber(names[i]) < slideNumber(names[j]) })
	out := Presentation{Width: w, Height: h, Fidelity: Approximate, Notes: []string{"Master/layout inheritance and group transforms are approximated"}}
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
		out.Slides = append(out.Slides, renderPPTSlide(root, w, h, z, rels, name, &out.Notes))
	}
	if len(out.Slides) == 0 {
		return Presentation{}, previewError(ErrArchiveInvalid, fmt.Errorf("PPTX contains no slides"))
	}
	return out, nil
}
func renderPPTSlide(root node, w, h float64, z *archive, rels map[string]relationship, slide string, notes *[]string) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("<svg xmlns=\"http://www.w3.org/2000/svg\" width=\"%.0f\" height=\"%.0f\" viewBox=\"0 0 %.0f %.0f\"><rect width=\"100%%\" height=\"100%%\" fill=\"white\"/>", w, h, w, h))
	for _, rel := range rels {
		if strings.Contains(rel.Type, "slideLayout") {
			if raw, ok := z.entries[path.Clean(path.Join(path.Dir(slide), rel.Target))]; ok {
				if layout, e := readNode(raw); e == nil {
					for _, item := range layout.child("spTree").Kids {
						if item.Name == "sp" {
							renderPPTShape(&b, item)
						}
					}
				}
			}
		}
	}
	tree := root.child("spTree")
	for _, shape := range tree.Kids {
		switch shape.Name {
		case "sp":
			renderPPTShape(&b, shape)
		case "pic":
			renderPPTPicture(&b, shape, z, rels, slide, notes)
		case "graphicFrame":
			renderPPTPlaceholder(&b, shape, "Chart", notes)
		case "cxnSp":
			renderPPTShape(&b, shape)
		case "grpSp":
			for _, child := range shape.Kids {
				if child.Name == "sp" {
					renderPPTShape(&b, child)
				}
			}
			unsupported(notes, "group transform approximated")
		}
	}
	b.WriteString("</svg>")
	return b.String()
}
func renderPPTShape(b *strings.Builder, n node) {
	pr := n.child("spPr")
	xf := pr.child("xfrm")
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
	fill := pptColor(pr.child("solidFill"))
	if fill == "" {
		fill = "none"
	}
	stroke := pptColor(pr.child("ln").child("solidFill"))
	if stroke == "" {
		stroke = "#333"
	}
	switch geom {
	case "ellipse", "oval":
		b.WriteString(fmt.Sprintf("<ellipse cx=\"%.0f\" cy=\"%.0f\" rx=\"%.0f\" ry=\"%.0f\" fill=\"%s\" stroke=\"%s\"/>", x+cx/2, y+cy/2, cx/2, cy/2, fill, stroke))
	case "line", "lineInv", "leftRightArrow", "rightArrow":
		b.WriteString(fmt.Sprintf("<line x1=\"%.0f\" y1=\"%.0f\" x2=\"%.0f\" y2=\"%.0f\" stroke=\"%s\" marker-end=\"url(#arrow)\"/>", x, y, x+cx, y+cy, stroke))
	default:
		rx := "0"
		if strings.Contains(geom, "roundRect") {
			rx = "100000"
		}
		b.WriteString(fmt.Sprintf("<rect x=\"%.0f\" y=\"%.0f\" width=\"%.0f\" height=\"%.0f\" rx=\"%s\" fill=\"%s\" stroke=\"%s\"/>", x, y, cx, cy, rx, fill, stroke))
	}
	text := presentationText(n.child("txBody"))
	if text != "" {
		size := float64(180000)
		color := "#222"
		bold, italic := "", ""
		if r := findNodes(n, "rPr"); len(r) > 0 {
			if v := atoi(r[0].attr("sz")); v > 0 {
				size = float64(v) * 100
			}
			if r[0].attr("b") == "1" {
				bold = " font-weight=\"bold\""
			}
			if r[0].attr("i") == "1" {
				italic = " font-style=\"italic\""
			}
		}
		if c := findNodes(n, "srgbClr"); len(c) > 0 && len(c[0].attr("val")) == 6 {
			color = "#" + c[0].attr("val")
		}
		align := "start"
		if p := findNodes(n, "pPr"); len(p) > 0 && p[0].attr("algn") == "ctr" {
			align = "middle"
		} else if len(p) > 0 && p[0].attr("algn") == "r" {
			align = "end"
		}
		b.WriteString(fmt.Sprintf("<text x=\"%.0f\" y=\"%.0f\" font-family=\"Arial\" font-size=\"%.0f\" fill=\"%s\" text-anchor=\"%s\"%s%s>%s</text>", x+60000, y+size+40000, size, color, align, bold, italic, esc(text)))
	}
}
func renderPPTPicture(b *strings.Builder, n node, z *archive, rels map[string]relationship, slide string, notes *[]string) {
	for _, blip := range findNodes(n, "blip") {
		rel, ok := rels[blip.attr("embed")]
		if !ok || rel.Mode == "External" {
			continue
		}
		part := path.Clean(path.Join(path.Dir(slide), rel.Target))
		data, ok := z.entries[part]
		if !ok {
			continue
		}
		mime := imageMedia(part)
		encoded := base64.StdEncoding.EncodeToString(data)
		b.WriteString(fmt.Sprintf("<image x=\"0\" y=\"0\" width=\"3200000\" height=\"1800000\" preserveAspectRatio=\"xMidYMid meet\" href=\"data:%s;base64,%s\"/>", mime, encoded))
		return
	}
	unsupported(notes, "unresolved presentation picture")
}
func renderPPTPlaceholder(b *strings.Builder, n node, label string, notes *[]string) {
	unsupported(notes, label+" placeholder")
	b.WriteString(fmt.Sprintf("<rect x=\"0\" y=\"0\" width=\"1800000\" height=\"600000\" fill=\"#eee\" stroke=\"#555\"/><text x=\"30000\" y=\"200000\" font-size=\"160000\">%s</text>", label))
	_ = n
}
func presentationText(n node) string {
	parts := []string{}
	for _, p := range n.children("p") {
		s := strings.TrimSpace(nodeText(p))
		if s == "" {
			continue
		}
		if p.child("pPr").child("buChar").Name != "" {
			s = "• " + s
		}
		parts = append(parts, s)
	}
	if len(parts) == 0 {
		return strings.TrimSpace(nodeText(n))
	}
	return strings.Join(parts, " · ")
}
func pptColor(n node) string {
	for _, c := range n.Kids {
		if c.Name == "srgbClr" && len(c.attr("val")) == 6 {
			return "#" + c.attr("val")
		}
		if c.Name == "schemeClr" {
			return "#333"
		}
	}
	return ""
}
func slideNumber(s string) int {
	base := strings.TrimSuffix(s[strings.LastIndex(s, "slide")+5:], ".xml")
	n, _ := strconv.Atoi(base)
	return n
}
func atoi64(s string) int64 { n, _ := strconv.ParseInt(s, 10, 64); return n }

func renderODP(ctx context.Context, data []byte) (Presentation, error) {
	z, err := readArchive(ctx, strings.NewReader(string(data)))
	if err != nil {
		return Presentation{}, err
	}
	raw, ok := z.entries["content.xml"]
	if !ok {
		return Presentation{}, previewError(ErrArchiveInvalid, fmt.Errorf("ODP has no content.xml"))
	}
	root, err := readNode(raw)
	if err != nil {
		return Presentation{}, err
	}
	out := Presentation{Width: 1024, Height: 768, Fidelity: Approximate}
	for _, page := range findNodes(root, "page") {
		if err := checkDocumentContext(ctx); err != nil {
			return Presentation{}, err
		}
		var b strings.Builder
		b.WriteString("<svg xmlns=\"http://www.w3.org/2000/svg\" width=\"1024\" height=\"768\" viewBox=\"0 0 1024 768\"><rect width=\"1024\" height=\"768\" fill=\"white\"/>")
		for _, shape := range page.Kids {
			if shape.Name != "frame" && shape.Name != "custom-shape" && shape.Name != "rect" && shape.Name != "ellipse" {
				continue
			}
			x, y, w, h := unitPX(shape.attr("x")), unitPX(shape.attr("y")), unitPX(shape.attr("width")), unitPX(shape.attr("height"))
			fill := "none"
			if c := shape.child("fill-color").Text; c != "" && len(c) == 7 {
				fill = c
			}
			tag := "rect"
			if shape.Name == "ellipse" {
				tag = "ellipse"
				b.WriteString(fmt.Sprintf("<ellipse cx=\"%g\" cy=\"%g\" rx=\"%g\" ry=\"%g\" fill=\"%s\" stroke=\"#333\"/>", x+w/2, y+h/2, w/2, h/2, fill))
			} else {
				b.WriteString(fmt.Sprintf("<%s x=\"%g\" y=\"%g\" width=\"%g\" height=\"%g\" fill=\"%s\" stroke=\"#333\"/>", tag, x, y, w, h, fill))
			}
			text := strings.TrimSpace(nodeText(shape))
			if text != "" {
				b.WriteString(fmt.Sprintf("<text x=\"%g\" y=\"%g\" font-size=\"20\">%s</text>", x+8, y+24, esc(text)))
			}
		}
		b.WriteString("</svg>")
		out.Slides = append(out.Slides, b.String())
	}
	if len(out.Slides) == 0 {
		return Presentation{}, previewError(ErrArchiveInvalid, fmt.Errorf("ODP contains no slides"))
	}
	out.Notes = append(out.Notes, "ODP master inheritance, gradients, and picture positioning are approximated")
	return out, nil
}
func unitPX(s string) float64 {
	n, _ := strconv.ParseFloat(strings.TrimSuffix(s, "cm"), 64)
	if strings.HasSuffix(s, "cm") {
		return n * 37.795
	}
	return n
}

var _ = time.Second
