package office

import (
	"log/slog"
	"sort"
	"strings"
)

func pptTheme(z *archive) map[string]string {
	out := map[string]string{"dk1": "#000000", "lt1": "#FFFFFF", "dk2": "#1F497D", "lt2": "#EEECE1"}
	names := make([]string, 0)
	for name := range z.entries {
		if strings.HasPrefix(name, "ppt/theme/") && strings.HasSuffix(name, ".xml") {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return out
	}
	root, err := readNode(z.entries[names[0]])
	if err != nil {
		return out
	}
	for _, scheme := range findNodes(root, "clrScheme") {
		for _, c := range scheme.Kids {
			if len(c.Kids) > 0 {
				if color := pptRGB(c.Kids[0].attr("val", "lastClr")); color != "" {
					out[c.Name] = color
				}
			}
		}
	}
	return out
}

func pptThemePart(z *archive, data []byte) {
	if len(data) == 0 {
		return
	}
	root, err := readNode(data)
	if err != nil {
		return
	}
	z.theme = map[string]string{"dk1": "#000000", "lt1": "#FFFFFF", "dk2": "#1F497D", "lt2": "#EEECE1"}
	for _, scheme := range findNodes(root, "clrScheme") {
		for _, c := range scheme.Kids {
			if len(c.Kids) > 0 {
				if color := pptRGB(c.Kids[0].attr("val", "lastClr")); color != "" {
					z.theme[c.Name] = color
				}
			}
		}
	}
	z.styleFills, z.styleLines = map[int]string{}, map[int]string{}
	for _, scheme := range findNodes(root, "fmtScheme") {
		for _, list := range scheme.Kids {
			var target map[int]string
			if list.Name == "fillStyleLst" {
				target = z.styleFills
			}
			if list.Name == "lnStyleLst" {
				target = z.styleLines
			}
			if target == nil {
				continue
			}
			for i, style := range list.Kids {
				color := ""
				if style.Name == "solidFill" {
					color = pptColor(style, z)
				} else {
					fills := findNodes(style, "solidFill")
					if len(fills) > 0 {
						color = pptColor(fills[0], z)
					}
				}
				if color != "" {
					target[i+1] = color
				}
			}
		}
	}
}

func withTextBody(layout, slideBody node) node {
	for i := range layout.Kids {
		if layout.Kids[i].Name == "txBody" && slideBody.Name != "" {
			layout.Kids[i] = mergeTextBody(layout.Kids[i], slideBody)
			return layout
		}
	}
	return layout
}

func inheritMasterPlaceholder(layout, master node) node {
	if layout.child("spPr").child("xfrm").Name == "" {
		found := false
		for i := range layout.Kids {
			if layout.Kids[i].Name == "spPr" {
				layout.Kids[i] = master.child("spPr")
				found = true
				break
			}
		}
		if !found {
			layout.Kids = append(layout.Kids, master.child("spPr"))
		}
	}
	masterBody := master.child("txBody")
	for i := range layout.Kids {
		if layout.Kids[i].Name != "txBody" {
			continue
		}
		body := &layout.Kids[i]
		masterBodyPr := masterBody.child("bodyPr")
		for bi := range body.Kids {
			if body.Kids[bi].Name == "bodyPr" {
				if len(masterBodyPr.Attr) != 0 || len(masterBodyPr.Kids) != 0 {
					slog.Debug("office presentation body properties inherited", "source", "master_placeholder", "attribute_count", len(masterBodyPr.Attr), "property_count", len(masterBodyPr.Kids))
				}
				mergeNodeDefaults(&body.Kids[bi], masterBodyPr)
				masterBodyPr = node{}
				break
			}
		}
		if masterBodyPr.Name != "" {
			if len(masterBodyPr.Attr) != 0 || len(masterBodyPr.Kids) != 0 {
				slog.Debug("office presentation body properties inherited", "source", "master_placeholder", "attribute_count", len(masterBodyPr.Attr), "property_count", len(masterBodyPr.Kids))
			}
			body.Kids = append(body.Kids, masterBodyPr)
		}
		masterParagraphs := masterBody.children("p")
		for pi := range body.Kids {
			if body.Kids[pi].Name != "p" {
				continue
			}
			p := &body.Kids[pi]
			if source, ok := paragraphAtLevel(masterParagraphs, paragraphLevel(*p)); ok {
				mergePPrIntoParagraph(p, source.child("pPr"), "master_placeholder")
			}
		}
	}
	return layout
}

func mergeTextBody(layoutBody, slideBody node) node {
	out := layoutBody
	out.Kids = append([]node(nil), layoutBody.Kids...)
	if slideBodyPr := slideBody.child("bodyPr"); slideBodyPr.Name != "" {
		found := false
		for i := range out.Kids {
			if out.Kids[i].Name == "bodyPr" {
				out.Kids[i] = cloneNode(out.Kids[i])
				overrideBodyPr(&out.Kids[i], slideBodyPr)
				found = true
				break
			}
		}
		if !found {
			out.Kids = append(out.Kids, cloneNode(slideBodyPr))
		}
	}
	paragraphs := slideBody.children("p")
	layoutParagraphs := layoutBody.children("p")
	for pi := range paragraphs {
		if source, ok := paragraphAtLevel(layoutParagraphs, paragraphLevel(paragraphs[pi])); ok {
			mergePPrIntoParagraph(&paragraphs[pi], source.child("pPr"), "layout_placeholder")
		}
		if source, ok := paragraphAtLevel(layoutParagraphs, paragraphLevel(paragraphs[pi])); ok {
			if defaults := findNodes(source, "defRPr"); len(defaults) > 0 {
				mergeRunDefaults(&paragraphs[pi], defaults[0])
			}
		}
		for ri := range paragraphs[pi].Kids {
			run := &paragraphs[pi].Kids[ri]
			if run.Name != "r" && run.Name != "fld" {
				continue
			}
			rp := -1
			for j := range run.Kids {
				if run.Kids[j].Name == "rPr" {
					rp = j
					break
				}
			}
			if rp < 0 {
				run.Kids = append(run.Kids, node{Name: "rPr", Attr: map[string]string{}})
				rp = len(run.Kids) - 1
			}
			if run.Kids[rp].Attr == nil {
				run.Kids[rp].Attr = map[string]string{}
			}
		}
	}
	kept := make([]node, 0, len(out.Kids)+len(paragraphs))
	for _, c := range out.Kids {
		if c.Name != "p" {
			kept = append(kept, c)
		}
	}
	out.Kids = append(kept, paragraphs...)
	return out
}

func paragraphLevel(p node) int {
	level := atoi(p.child("pPr").attr("lvl"))
	if level < 0 || level > 8 {
		return 0
	}
	return level
}

func paragraphAtLevel(paragraphs []node, level int) (node, bool) {
	for _, p := range paragraphs {
		if paragraphLevel(p) == level {
			return p, true
		}
	}
	return node{}, false
}

func mergeNodeDefaults(dst *node, src node) {
	if dst.Attr == nil {
		dst.Attr = map[string]string{}
	}
	for key, value := range src.Attr {
		if dst.Attr[key] == "" {
			dst.Attr[key] = value
		}
	}
	for _, child := range src.Kids {
		if !hasChild(*dst, child.Name) {
			dst.Kids = append(dst.Kids, child)
		}
	}
}

func withSlideGeometry(layout, slide node) node {
	slideXfrm := slide.child("spPr").child("xfrm")
	if slideXfrm.Name == "" {
		return layout
	}
	for i := range layout.Kids {
		if layout.Kids[i].Name != "spPr" {
			continue
		}
		// layout.Kids[i] may be the shared cached spPr: replace it with a copy.
		sp := layout.Kids[i]
		sp.Kids = append([]node(nil), sp.Kids...)
		layout.Kids[i] = sp
		for j := range sp.Kids {
			if sp.Kids[j].Name == "xfrm" {
				sp.Kids[j] = slideXfrm
				return layout
			}
		}
		layout.Kids[i].Kids = append(sp.Kids, slideXfrm)
		return layout
	}
	layout.Kids = append(layout.Kids, node{Name: "spPr", Kids: []node{slideXfrm}})
	return layout
}

func pptShapeBox(n node) (x, y, w, h float64) {
	xf := n.child("spPr").child("xfrm")
	if xf.Name == "" {
		xf = n.child("xfrm")
	}
	off, ext := xf.child("off"), xf.child("ext")
	x, y, w, h = float64(atoi64(off.attr("x"))), float64(atoi64(off.attr("y"))), 1800000, 600000
	if v := atoi64(ext.attr("cx")); v > 0 {
		w = float64(v)
	}
	if v := atoi64(ext.attr("cy")); v > 0 {
		h = float64(v)
	}
	return
}

func pptRGB(value string) string {
	if len(value) != 6 {
		return ""
	}
	for _, c := range value {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return ""
		}
	}
	return "#" + value
}

func pptShapeTree(root node) node {
	if tree := root.child("cSld").child("spTree"); tree.Name != "" {
		return tree
	}
	return root.child("spTree")
}
