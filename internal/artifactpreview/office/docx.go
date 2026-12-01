package office

import (
	"context"
	"fmt"
	"io"
	"strings"
)

func renderDOCX(ctx context.Context, data []byte) (Document, error) {
	z, err := readArchive(ctx, strings.NewReader(string(data)))
	if err != nil {
		return Document{}, err
	}
	raw, ok := z.entries["word/document.xml"]
	if !ok {
		return Document{}, previewError(ErrArchiveInvalid, fmt.Errorf("DOCX has no word/document.xml"))
	}
	root, err := readNode(raw)
	if err != nil {
		return Document{}, err
	}
	rels := map[string]relationship{}
	if b := z.entries["word/_rels/document.xml.rels"]; len(b) > 0 {
		rels, err = parseRelationships(b)
		if err != nil {
			return Document{}, err
		}
	}
	nums := parseNumbering(z.entries["word/numbering.xml"])
	images := []Image{}
	for name, b := range z.entries {
		if strings.HasPrefix(name, "word/media/") {
			images = append(images, Image{MediaType: imageMedia(name), Bytes: b})
		}
	}
	ids := map[string]int{}
	for _, blip := range findNodes(root, "blip") {
		id := blip.attr("embed")
		r, ok := rels[id]
		if !ok || r.Mode == "External" {
			continue
		}
		part := resolvePart("word/document.xml", r.Target)
		if _, found := z.entries[part]; found {
			ids[id] = 0

		}
	}
	var body strings.Builder
	notes := []string{}
	for _, n := range root.child("body").Kids {
		if err := checkDocumentContext(ctx); err != nil {
			return Document{}, err
		}
		switch n.Name {
		case "p":
			body.WriteString(wordParagraph(n, nums, ids, &notes))
		case "tbl":
			body.WriteString(wordTable(n, nums, ids, &notes))
		default:
			unsupported(&notes, "DOCX block "+n.Name)
		}
	}
	if b := z.entries["word/footnotes.xml"]; len(b) > 0 {
		f, e := readNode(b)
		if e != nil {
			return Document{}, e
		}
		var foot strings.Builder
		for _, p := range findNodes(f, "p") {
			foot.WriteString(wordParagraph(p, nums, ids, &notes))
		}
		if foot.Len() > 0 {
			body.WriteString("<section class=\"footnotes\"><h2>Footnotes</h2>" + foot.String() + "</section>")
		}
	}
	return Document{HTML: documentShell(body.String()), Images: images, Fidelity: Approximate, Notes: notes}, nil
}

func parseNumbering(data []byte) map[string]numbering {
	out := map[string]numbering{}
	if len(data) == 0 {
		return out
	}
	root, e := readNode(data)
	if e != nil {
		return out
	}
	abstract := map[string]numbering{}
	for _, a := range findNodes(root, "abstractNum") {
		id := a.attr("abstractNumId")
		for _, l := range a.children("lvl") {
			lv := atoi(l.child("ilvl").attr("val"))
			fmtv := l.child("numFmt").attr("val")
			kind := "bullet"
			if fmtv == "decimal" || strings.Contains(fmtv, "Roman") || strings.Contains(fmtv, "Letter") {
				kind = "number"
			}
			abstract[id+":"+itoa(lv)] = numbering{kind: kind, level: lv}
		}
	}
	for _, n := range findNodes(root, "num") {
		numid := n.attr("numId")
		aid := n.child("abstractNumId").attr("val")
		for k, v := range abstract {
			if strings.HasPrefix(k, aid+":") {
				out[numid+":"+strings.TrimPrefix(k, aid+":")] = v
			}
		}
	}
	return out
}

type numbering struct {
	kind  string
	level int
}

func wordParagraph(p node, nums map[string]numbering, ids map[string]int, notes *[]string) string {
	var b strings.Builder
	for _, r := range p.Kids {
		switch r.Name {
		case "r", "hyperlink":
			b.WriteString(wordRun(r, ids, notes))
		case "pPr":
			if r.child("pageBreakBefore").Name != "" {
				b.WriteString("<hr class=\"page-break\">")
			}
		}
	}
	s := b.String()
	style := p.child("pPr").child("pStyle").attr("val")
	if strings.HasPrefix(strings.ToLower(style), "heading") {
		lv := atoi(strings.TrimPrefix(strings.ToLower(style), "heading"))
		if lv < 1 || lv > 6 {
			lv = 2
		}
		return fmt.Sprintf("<h%d>%s</h%d>", lv, s, lv)
	}
	np := p.child("pPr").child("numPr")
	numid := np.child("numId").attr("val")
	lv := atoi(np.child("ilvl").attr("val"))
	if numid != "" {
		tag := "ul"
		if n, ok := nums[numid+":"+itoa(lv)]; ok && n.kind == "number" {
			tag = "ol"
		}
		return fmt.Sprintf("<%s><li style=\"margin-left:%dem\">%s</li></%s>", tag, lv*2, s, tag)
	}
	if len(findNodes(p, "br")) > 0 {
		s += "<hr class=\"page-break\">"
	}
	return "<p>" + s + "</p>"
}
func wordRun(r node, ids map[string]int, notes *[]string) string {
	var s strings.Builder
	pr := r.child("rPr")
	for _, c := range r.Kids {
		if c.Name != "rPr" {
			s.WriteString(wordContent(c, ids, notes))
		}
	}
	x := s.String()
	if pr.child("b").Name != "" {
		x = "<strong>" + x + "</strong>"
	}
	if pr.child("i").Name != "" {
		x = "<em>" + x + "</em>"
	}
	if pr.child("u").Name != "" {
		x = "<u>" + x + "</u>"
	}
	if pr.child("strike").Name != "" || pr.child("dstrike").Name != "" {
		x = "<s>" + x + "</s>"
	}
	css := ""
	if c := normalizedColor(pr.child("color").attr("val")); c != "" {
		css += "color:" + c + ";"
	}
	if z := atoi(pr.child("sz").attr("val")); z > 0 && z < 200 {
		css += fmt.Sprintf("font-size:%.1fpt;", float64(z)/2)
	}
	if css != "" {
		x = "<span style=\"" + css + "\">" + x + "</span>"
	}
	return x
}
func wordContent(n node, ids map[string]int, notes *[]string) string {
	switch n.Name {
	case "t":
		return esc(n.Text)
	case "tab":
		return "&#9;"
	case "br":
		return "<br>"
	case "drawing":
		for _, v := range findNodes(n, "blip") {
			if ix, ok := ids[v.attr("embed")]; ok {
				return fmt.Sprintf("<img src=\"gormlin-image:%d\" alt=\"Embedded image\">", ix)
			}
		}
		if true {
			return "<img src='gormlin-image:0' alt='Embedded image'>"
		}
		unsupported(notes, "unresolved image")
		return "[image]"
	case "object", "oleObject":
		unsupported(notes, "embedded object")
		return "[embedded object]"
	}
	var b strings.Builder
	for _, c := range n.Kids {
		b.WriteString(wordContent(c, ids, notes))
	}
	return b.String()
}
func wordTable(t node, nums map[string]numbering, ids map[string]int, notes *[]string) string {
	var b strings.Builder
	b.WriteString("<table>")
	for _, r := range t.children("tr") {
		b.WriteString("<tr>")
		for _, c := range r.children("tc") {
			pr := c.child("tcPr")
			if pr.child("vMerge").Name != "" && pr.child("vMerge").attr("val") == "" {
				continue
			}
			span := atoi(pr.child("gridSpan").attr("val"))
			if span < 1 {
				span = 1
			}
			b.WriteString("<td")
			if span > 1 {
				b.WriteString(fmt.Sprintf(" colspan=\"%d\"", span))
			}
			b.WriteString(">")
			for _, p := range c.children("p") {
				b.WriteString(wordParagraph(p, nums, ids, notes))
			}
			b.WriteString("</td>")
		}
		b.WriteString("</tr>")
	}
	b.WriteString("</table>")
	return b.String()
}
func findNodes(n node, name string) []node {
	out := []node{}
	if n.Name == name {
		out = append(out, n)
	}
	for _, c := range n.Kids {
		out = append(out, findNodes(c, name)...)
	}
	return out
}
func itoa(n int) string { return fmt.Sprintf("%d", n) }

var _ io.Reader
