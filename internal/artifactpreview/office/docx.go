package office

import (
	"bytes"
	"context"
	"fmt"
	"strings"
)

func renderDOCX(ctx context.Context, data []byte) (Document, error) {
	z, err := readArchive(ctx, bytes.NewReader(data))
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
	styleNums := parseStyleNumbering(z.entries["word/styles.xml"])
	images := []Image{}
	imageBytes := 0
	ids := map[string]int{}
	for _, blip := range findNodes(root, "blip") {
		id := blip.attr("embed")
		if _, seen := ids[id]; seen {
			continue
		}
		r, ok := rels[id]
		if !ok || r.Mode == "External" {
			continue
		}
		part := resolvePart("word/document.xml", r.Target)
		if b, found := z.entries[part]; found && strings.HasPrefix(part, "word/media/") {
			imageBytes += len(b)
			if imageBytes > maxOutputBytes {
				return Document{}, previewError(ErrOutputLimit, fmt.Errorf("embedded DOCX images exceed output limit"))
			}
			ids[id] = len(images)
			images = append(images, Image{MediaType: imageMedia(part), Bytes: b})
		}
	}
	var body strings.Builder
	notes := []string{}
	openList, openKey := "", ""
	listCounts := map[string]int{}
	for _, n := range root.child("body").Kids {
		if err := checkDocumentContext(ctx); err != nil {
			return Document{}, err
		}
		switch n.Name {
		case "p":
			if tag, key := wordList(n, nums, styleNums); tag != "" {
				if openList != tag || openKey != key {
					if openList != "" {
						body.WriteString("</" + openList + ">")
					}
					startAttr := ""
					if tag == "ol" && listCounts[key] > 0 {
						startAttr = fmt.Sprintf(" start=\"%d\"", listCounts[key]+1)
					}
					body.WriteString("<" + tag + startAttr + ">")
					openList, openKey = tag, key
				}
				item, err := wordParagraph(ctx, n, nums, styleNums, ids, &notes)
				if err != nil {
					return Document{}, err
				}
				if start := strings.Index(item, "<li"); start >= 0 {
					if tail := strings.Index(item[start:], ">"); tail >= 0 {
						end := start + tail
						if close := strings.LastIndex(item, "</li>"); close > end {
							body.WriteString(item[start : close+5])
							if tag == "ol" {
								listCounts[key]++
							}
						}
					}
				}
			} else {
				if openList != "" {
					body.WriteString("</" + openList + ">")
					openList, openKey = "", ""
				}
				paragraph, err := wordParagraph(ctx, n, nums, styleNums, ids, &notes)
				if err != nil {
					return Document{}, err
				}
				body.WriteString(paragraph)
			}
		case "tbl":
			if openList != "" {
				body.WriteString("</" + openList + ">")
				openList, openKey = "", ""
			}
			table, err := wordTable(ctx, n, nums, styleNums, ids, &notes)
			if err != nil {
				return Document{}, err
			}
			body.WriteString(table)
		default:
			unsupported(&notes, "DOCX block "+n.Name)
		}
		if err := checkOutputSize(body.Len()); err != nil {
			return Document{}, err
		}
	}
	if openList != "" {
		body.WriteString("</" + openList + ">")
	}
	if b := z.entries["word/footnotes.xml"]; len(b) > 0 {
		f, e := readNode(b)
		if e != nil {
			return Document{}, e
		}
		var foot strings.Builder
		for _, p := range findNodes(f, "p") {
			paragraph, err := wordParagraph(ctx, p, nums, styleNums, ids, &notes)
			if err != nil {
				return Document{}, err
			}
			foot.WriteString(paragraph)
		}
		if foot.Len() > 0 {
			body.WriteString("<section class=\"footnotes\"><h2>Footnotes</h2>" + foot.String() + "</section>")
		}
	}
	return Document{HTML: documentShell(body.String()), Images: images, Fidelity: Approximate, Notes: notes}, nil
}

func wordParagraph(ctx context.Context, p node, nums map[string]numbering, styleNums map[string]string, ids map[string]int, notes *[]string) (string, error) {
	var b strings.Builder
	for i, r := range p.Kids {
		if i&255 == 0 {
			if err := checkDocumentContext(ctx); err != nil {
				return "", err
			}
		}
		switch r.Name {
		case "r", "hyperlink":
			text, err := wordRun(ctx, r, ids, notes)
			if err != nil {
				return "", err
			}
			b.WriteString(text)
		case "pPr":
			if wordOn(r.child("pageBreakBefore")) {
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
		return fmt.Sprintf("<h%d>%s</h%d>", lv, s, lv), nil
	}
	if tag, key := wordList(p, nums, styleNums); tag != "" {
		lv := atoi(key[strings.LastIndex(key, ":")+1:])
		return fmt.Sprintf("<%s><li style=\"margin-left:%dem\">%s</li></%s>", tag, lv*2, s, tag), nil
	}
	return "<p>" + s + "</p>", nil
}
func wordRun(ctx context.Context, r node, ids map[string]int, notes *[]string) (string, error) {
	var s strings.Builder
	pr := r.child("rPr")
	for i, c := range r.Kids {
		if i&255 == 0 {
			if err := checkDocumentContext(ctx); err != nil {
				return "", err
			}
		}
		if c.Name != "rPr" {
			text, err := wordContent(ctx, c, ids, notes)
			if err != nil {
				return "", err
			}
			s.WriteString(text)
		}
	}
	x := s.String()
	if wordOn(pr.child("b")) {
		x = "<strong>" + x + "</strong>"
	}
	if wordOn(pr.child("i")) {
		x = "<em>" + x + "</em>"
	}
	if wordOn(pr.child("u")) && pr.child("u").attr("val") != "none" {
		x = "<u>" + x + "</u>"
	}
	if wordOn(pr.child("strike")) || wordOn(pr.child("dstrike")) {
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
	return x, nil
}
func wordContent(ctx context.Context, n node, ids map[string]int, notes *[]string) (string, error) {
	switch n.Name {
	case "t":
		return esc(n.Text), nil
	case "tab":
		return "&#9;", nil
	case "br":
		if n.attr("type") == "page" {
			return "<hr class=\"page-break\">", nil
		}
		return "<br>", nil
	case "drawing":
		for _, v := range findNodes(n, "blip") {
			if ix, ok := ids[v.attr("embed")]; ok {
				return fmt.Sprintf("<img src=\"gormlin-image:%d\" alt=\"Embedded image\">", ix), nil
			}
		}
		unsupported(notes, "unresolved image")
		return "", nil
	case "object", "oleObject":
		unsupported(notes, "embedded object")
		return "[embedded object]", nil
	}
	var b strings.Builder
	for i, c := range n.Kids {
		if i&255 == 0 {
			if err := checkDocumentContext(ctx); err != nil {
				return "", err
			}
		}
		text, err := wordContent(ctx, c, ids, notes)
		if err != nil {
			return "", err
		}
		b.WriteString(text)
	}
	return b.String(), nil
}
func wordOn(n node) bool {
	if n.Name == "" {
		return false
	}
	v := strings.ToLower(n.attr("val"))
	return v == "" || v == "1" || v == "true" || v == "on"
}
