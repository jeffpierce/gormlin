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
			if c := odpColor(shape.child("fill-color").Text); c != "" {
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
			for _, img := range findNodes(shape, "image") {
				href := img.attr("href")
				if strings.Contains(href, "://") || strings.HasPrefix(href, "//") {
					unsupported(&out.Notes, "external ODP picture omitted")
					continue
				}
				part := resolvePart("content.xml", href)
				if raw := z.entries[part]; len(raw) > 0 {
					b.WriteString(fmt.Sprintf("<image x=\"%g\" y=\"%g\" width=\"%g\" height=\"%g\" preserveAspectRatio=\"xMidYMid meet\" href=\"data:%s;base64,%s\"/>", x, y, w, h, imageMedia(part), base64.StdEncoding.EncodeToString(raw)))
				} else {
					unsupported(&out.Notes, "unresolved ODP picture omitted")
				}
			}
		}
		b.WriteString("</svg>")
		out.Slides = append(out.Slides, b.String())
	}
	if len(out.Slides) == 0 {
		return Presentation{}, previewError(ErrArchiveInvalid, fmt.Errorf("ODP contains no slides"))
	}
	out.Notes = append(out.Notes, "ODP page dimensions, inherited styles, and gradient backgrounds are approximated")
	return out, nil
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
