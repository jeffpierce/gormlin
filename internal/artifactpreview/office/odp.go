package office

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"math"
	"strconv"
	"strings"
)

func renderODP(ctx context.Context, data []byte) (Presentation, error) {
	z, err := readArchive(ctx, bytes.NewReader(data))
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
	styles := node{}
	if rawStyles := z.entries["styles.xml"]; len(rawStyles) > 0 {
		styles, err = readNode(rawStyles)
		if err != nil {
			return Presentation{}, err
		}
	}
	for _, automatic := range findNodes(root, "automatic-styles") {
		styles.Kids = append(styles.Kids, automatic.Kids...)
	}
	out := Presentation{Width: 1024, Height: 768, Fidelity: Approximate}
	for _, layout := range findNodes(styles, "page-layout") {
		props := layout.child("page-layout-properties")
		if w, h := unitPX(props.attr("page-width")), unitPX(props.attr("page-height")); w > 0 && h > 0 {
			out.Width, out.Height = w, h
			break
		}
	}
	for _, page := range findNodes(root, "page") {
		if err := checkDocumentContext(ctx); err != nil {
			return Presentation{}, err
		}
		z.outputBytes = 0
		for _, previous := range out.Slides {
			z.outputBytes += len(previous)
		}
		var b strings.Builder
		b.WriteString(fmt.Sprintf("<svg xmlns=\"http://www.w3.org/2000/svg\" width=\"%g\" height=\"%g\" viewBox=\"0 0 %g %g\">", out.Width, out.Height, out.Width, out.Height))
		pageStyle := odpStyle(styles, page.attrNS("style-name", "drawing"))
		if pageStyle.Name == "" {
			pageStyle = odpStyle(styles, page.attr("style-name"))
		}
		pageProps := pageStyle.child("drawing-page-properties")
		background := "white"
		if strings.EqualFold(pageProps.attr("fill"), "solid") {
			if c := odpColor(pageProps.attr("fill-color")); c != "" {
				background = c
			}
		}
		b.WriteString(fmt.Sprintf("<rect width=\"100%%\" height=\"100%%\" fill=\"%s\"/>", background))
		master := odpMaster(styles, page.attr("master-page-name"))
		renderODPShapes(ctx, &b, master.Kids, styles, z, "styles.xml", &out.Notes)
		renderODPShapes(ctx, &b, page.Kids, styles, z, "content.xml", &out.Notes)
		if z.outputErr != nil {
			return Presentation{}, z.outputErr
		}
		b.WriteString("</svg>")
		if err := checkOutputSize(z.outputBytes + b.Len()); err != nil {
			return Presentation{}, err
		}
		out.Slides = append(out.Slides, b.String())
	}
	if len(out.Slides) == 0 {
		return Presentation{}, previewError(ErrArchiveInvalid, fmt.Errorf("ODP contains no slides"))
	}
	out.Notes = append(out.Notes, "ODP page dimensions, inherited styles, and gradient backgrounds are approximated")
	return out, nil
}

func odpMaster(styles node, name string) node {
	for _, master := range findNodes(styles, "master-page") {
		if master.attr("name") == name {
			return master
		}
	}
	return node{}
}

func renderODPShapes(ctx context.Context, b *strings.Builder, shapes []node, styles node, z *archive, base string, notes *[]string) {
	for _, shape := range shapes {
		if err := checkDocumentContext(ctx); err != nil {
			z.outputErr = err
			return
		}
		if shape.Name != "frame" && shape.Name != "custom-shape" && shape.Name != "rect" && shape.Name != "ellipse" {
			continue
		}
		x, y, w, h := unitPX(shape.attr("x")), unitPX(shape.attr("y")), unitPX(shape.attr("width")), unitPX(shape.attr("height"))
		fill := "none"
		styleName := shape.attrNS("style-name", "drawing")
		if styleName == "" {
			styleName = shape.attr("style-name")
		}
		style := odpStyle(styles, styleName)
		graphic := style.child("graphic-properties")
		if strings.EqualFold(graphic.attr("fill"), "solid") {
			if c := odpColor(graphic.attr("fill-color")); c != "" {
				fill = c
			}
		}
		if c := odpColor(shape.child("fill-color").Text); c != "" {
			fill = c
		}
		tag := "rect"
		stroke := "none"
		if strings.EqualFold(graphic.attr("stroke"), "solid") {
			if c := odpColor(graphic.attr("stroke-color")); c != "" {
				stroke = c
			}
		}
		if shape.Name == "ellipse" {
			b.WriteString(fmt.Sprintf("<ellipse cx=\"%g\" cy=\"%g\" rx=\"%g\" ry=\"%g\" fill=\"%s\" stroke=\"%s\"/>", x+w/2, y+h/2, w/2, h/2, fill, stroke))
		} else {
			b.WriteString(fmt.Sprintf("<%s x=\"%g\" y=\"%g\" width=\"%g\" height=\"%g\" fill=\"%s\" stroke=\"%s\"/>", tag, x, y, w, h, fill, stroke))
		}
		renderODPText(b, shape, style, styles, x, y, w, h)
		for _, img := range findNodes(shape, "image") {
			href := img.attr("href")
			if strings.Contains(href, "://") || strings.HasPrefix(href, "//") {
				unsupported(notes, "external ODP picture omitted")
				continue
			}
			part := resolvePart(base, href)
			if raw := z.entries[part]; len(raw) > 0 {
				if !reserveSVGImage(z, b.Len(), len(raw)) {
					return
				}
				b.WriteString(fmt.Sprintf("<image x=\"%g\" y=\"%g\" width=\"%g\" height=\"%g\" preserveAspectRatio=\"xMidYMid meet\" href=\"data:%s;base64,%s\"/>", x, y, w, h, imageMedia(part), base64.StdEncoding.EncodeToString(raw)))
			} else {
				unsupported(notes, "unresolved ODP picture omitted")
			}
		}
		if z.outputBytes+b.Len() > maxOutputBytes {
			z.outputErr = previewError(ErrOutputLimit, fmt.Errorf("ODP slide exceeds rendered output limit"))
			return
		}
	}
}

func odpStyle(styles node, name string) node {
	for _, s := range findNodes(styles, "style") {
		if s.attr("name") == name {
			return s
		}
	}
	return node{}
}
func odpFontPX(value string) float64 {
	n, _ := strconv.ParseFloat(strings.TrimRight(value, "ptpx%"), 64)
	switch {
	case strings.HasSuffix(value, "pt"):
		return n * 96 / 72
	case strings.HasSuffix(value, "px"):
		return n
	case strings.HasSuffix(value, "%"):
		return n * 0.16
	}
	return 0
}

func odpText(n node) string {
	var lines []string
	var visit func(node, bool)
	visit = func(cur node, bullet bool) {
		if cur.Name == "list-item" {
			bullet = true
		}
		if cur.Name == "p" {
			line := strings.TrimSpace(nodeText(cur))
			if line != "" {
				if bullet {
					line = "• " + line
				}
				lines = append(lines, line)
			}
			return
		}
		for _, child := range cur.Kids {
			visit(child, bullet)
		}
	}
	visit(n, false)
	return strings.Join(lines, "\n")
}
func unitPX(s string) float64 {
	n, _ := strconv.ParseFloat(strings.TrimSuffix(s, "cm"), 64)
	if strings.HasSuffix(s, "cm") {
		n *= 37.795
	}
	if math.IsNaN(n) || math.IsInf(n, 0) || n < 0 || n > 1000000 {
		return 0
	}
	return n
}

func odpColor(value string) string {
	if len(value) != 7 || value[0] != '#' {
		return ""
	}
	if pptRGB(value[1:]) == "" {
		return ""
	}
	return value
}
