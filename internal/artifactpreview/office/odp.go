package office

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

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
