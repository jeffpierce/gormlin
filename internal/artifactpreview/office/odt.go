package office

import (
	"context"
	"fmt"
	"strings"
)

func renderODT(ctx context.Context, data []byte) (Document, error) {
	z, err := readArchive(ctx, strings.NewReader(string(data)))
	if err != nil {
		return Document{}, err
	}
	content, ok := z.entries["content.xml"]
	if !ok {
		return Document{}, previewError(ErrArchiveInvalid, fmt.Errorf("ODT has no content.xml"))
	}
	root, err := readNode(content)
	if err != nil {
		return Document{}, err
	}
	styles := map[string]string{}
	if b := z.entries["styles.xml"]; len(b) > 0 {
		styles = parseODTStyles(b)
	}
	var images []Image
	imageIndex := map[string]int{}
	for _, im := range findNodes(root, "image") {
		href := im.attr("href")
		if href == "" || strings.Contains(href, ":") || strings.HasPrefix(href, "/") {
			continue
		}
		name := strings.TrimPrefix(href, "./")
		b, ok := z.entries[name]
		if !ok {
			continue
		}
		if _, seen := imageIndex[href]; seen {
			continue
		}
		imageIndex[href] = len(images)
		images = append(images, Image{MediaType: imageMedia(name), Bytes: b})
	}
	body := root.child("body").child("text")
	var out strings.Builder
	notes := []string{}
	for _, c := range body.Kids {
		if err := checkDocumentContext(ctx); err != nil {
			return Document{}, err
		}
		out.WriteString(renderODTNode(c, styles, imageIndex, &notes))
	}
	return Document{HTML: documentShell(out.String()), Images: images, Fidelity: Approximate, Notes: notes}, nil
}
func parseODTStyles(data []byte) map[string]string {
	out := map[string]string{}
	root, err := readNode(data)
	if err != nil {
		return out
	}
	for _, s := range findNodes(root, "style") {
		name := s.attr("name")
		p := s.child("text-properties")
		css := ""
		if p.attr("font-weight") == "bold" {
			css += "font-weight:bold;"
		}
		if p.attr("font-style") == "italic" {
			css += "font-style:italic;"
		}
		if p.attr("text-underline-style") != "" {
			css += "text-decoration:underline;"
		}
		if c := normalizedColor(p.attr("color")); c != "" {
			css += "color:" + c + ";"
		}
		if size := p.attr("font-size"); strings.HasSuffix(size, "pt") {
			css += "font-size:" + esc(size) + ";"
		}
		if name != "" && css != "" {
			out[name] = css
		}
	}
	return out
}
func renderODTNode(n node, styles map[string]string, images map[string]int, notes *[]string) string {
	switch n.Name {
	case "p", "h":
		content := renderODTInline(n, styles, images, notes)
		if n.Name == "h" {
			level := atoi(n.attr("outline-level"))
			if level < 1 || level > 6 {
				level = 1
			}
			return fmt.Sprintf("<h%d>%s</h%d>", level, content, level)
		}
		if n.attr("style-name") != "" && strings.Contains(strings.ToLower(n.attr("style-name")), "heading") {
			return "<h2>" + content + "</h2>"
		}
		return "<p>" + content + "</p>"
	case "list":
		tag := "ul"
		if n.attr("style-name") != "" {
			tag = "ol"
		}
		var b strings.Builder
		b.WriteString("<" + tag + ">")
		for _, i := range n.children("list-item") {
			b.WriteString("<li>")
			for _, c := range i.Kids {
				b.WriteString(renderODTNode(c, styles, images, notes))
			}
			b.WriteString("</li>")
		}
		b.WriteString("</" + tag + ">")
		return b.String()
	case "table":
		var b strings.Builder
		b.WriteString("<table>")
		for _, row := range findNodes(n, "table-row") {
			b.WriteString("<tr>")
			for _, cell := range row.Kids {
				if cell.Name != "table-cell" && cell.Name != "covered-table-cell" {
					continue
				}
				if cell.Name == "covered-table-cell" {
					continue
				}
				col := atoi(cell.attr("number-columns-spanned"))
				rowspan := atoi(cell.attr("number-rows-spanned"))
				if col < 1 {
					col = 1
				}
				b.WriteString("<td")
				if col > 1 {
					b.WriteString(fmt.Sprintf(" colspan=\"%d\"", col))
				}
				if rowspan > 1 {
					b.WriteString(fmt.Sprintf(" rowspan=\"%d\"", rowspan))
				}
				b.WriteString(">")
				for _, c := range cell.Kids {
					b.WriteString(renderODTNode(c, styles, images, notes))
				}
				b.WriteString("</td>")
			}
			b.WriteString("</tr>")
		}
		b.WriteString("</table>")
		return b.String()
	case "note":
		var b strings.Builder
		for _, c := range findNodes(n, "note-body") {
			for _, p := range c.Kids {
				b.WriteString(renderODTNode(p, styles, images, notes))
			}
		}
		if b.Len() > 0 {
			return "<aside class=\"footnotes\">" + b.String() + "</aside>"
		}
		return ""
	case "soft-page-break":
		return "<hr class=\"page-break\">"
	default:
		if n.Name == "tracked-changes" {
			unsupported(notes, "tracked changes")
		}
		return ""
	}
}
func renderODTInline(n node, styles map[string]string, images map[string]int, notes *[]string) string {
	var b strings.Builder
	if n.Text != "" {
		b.WriteString(esc(n.Text))
	}
	for _, c := range n.Kids {
		switch c.Name {
		case "span":
			s := renderODTInline(c, styles, images, notes)
			css := styles[c.attr("style-name")]
			if css != "" {
				b.WriteString("<span style=\"" + css + "\">" + s + "</span>")
			} else {
				b.WriteString(s)
			}
		case "a":
			b.WriteString(renderODTInline(c, styles, images, notes))
		case "image":
			if i, ok := images[c.attr("href")]; ok {
				b.WriteString(fmt.Sprintf("<img src=\"gormlin-image:%d\" alt=\"Embedded image\">", i))
			} else {
				unsupported(notes, "unresolved image")
			}
		case "s":
			count := atoi(c.attr("c"))
			if count < 1 {
				count = 1
			}
			if count > 100 {
				count = 100
			}
			b.WriteString(strings.Repeat("&nbsp;", count))
		case "tab":
			b.WriteString("&#9;")
		case "line-break":
			b.WriteString("<br>")
		case "soft-page-break":
			b.WriteString("<hr class=\"page-break\">")
		default:
			b.WriteString(renderODTInline(c, styles, images, notes))
		}
	}
	return b.String()
}
