package office

import (
	"log/slog"
	"strings"
)

func inheritMasterTxStyle(shape, txStyles node, key string) node {
	kind := strings.SplitN(key, "/", 2)[0]
	styleName := "otherStyle"
	if kind == "title" || kind == "ctrTitle" || kind == "subTitle" {
		styleName = "titleStyle"
	} else if kind == "body" {
		styleName = "bodyStyle"
	}
	style := txStyles.child(styleName)
	if style.Name == "" {
		return shape
	}
	for bi := range shape.Kids {
		if shape.Kids[bi].Name != "txBody" {
			continue
		}
		body := &shape.Kids[bi]
		for pi := range body.Kids {
			p := &body.Kids[pi]
			if p.Name != "p" {
				continue
			}
			level := atoi(p.child("pPr").attr("lvl")) + 1
			if level < 1 || level > 9 {
				level = 1
			}
			levelStyle := style.child("lvl" + itoa(level) + "pPr")
			if levelStyle.Name == "" {
				levelStyle = style.child("lvl1pPr")
			}
			if levelStyle.Name != "" {
				mergePPrIntoParagraph(p, levelStyle, "master_tx_styles")
			}
			if defaults := findNodes(style, "defRPr"); len(defaults) > 0 {
				mergeRunDefaults(p, defaults[0])
			}
			if defaults := findNodes(levelStyle, "defRPr"); len(defaults) > 0 {
				mergeRunDefaults(p, defaults[0])
			}
		}
	}
	return shape
}

func mergePPrIntoParagraph(p *node, source node, provenance string) {
	var ppr *node
	for i := range p.Kids {
		if p.Kids[i].Name == "pPr" {
			ppr = &p.Kids[i]
			break
		}
	}
	if ppr == nil {
		p.Kids = append(p.Kids, node{Name: "pPr", Attr: map[string]string{}})
		ppr = &p.Kids[len(p.Kids)-1]
	}
	mergeParagraphProperties(ppr, source)
	if len(source.Attr) != 0 || len(source.Kids) != 0 {
		slog.Debug("office presentation paragraph properties inherited", "source", provenance, "level", paragraphLevel(*p), "attribute_count", len(source.Attr), "property_count", len(source.Kids))
	}
}

func mergeParagraphProperties(dst *node, src node) {
	if dst.Attr == nil {
		dst.Attr = map[string]string{}
	}
	for key, value := range src.Attr {
		if dst.Attr[key] == "" {
			dst.Attr[key] = value
		}
	}
	for _, child := range src.Kids {
		if isBulletProperty(child.Name) {
			for i := range dst.Kids {
				if isBulletProperty(dst.Kids[i].Name) {
					goto next
				}
			}
		} else if hasChild(*dst, child.Name) {
			continue
		}
		dst.Kids = append(dst.Kids, child)
	next:
	}
}

func isBulletProperty(name string) bool {
	return name == "buChar" || name == "buAutoNum" || name == "buNone"
}

func mergeRunDefaults(p *node, defaults node) {
	for i := range p.Kids {
		run := &p.Kids[i]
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
		for key, value := range defaults.Attr {
			if run.Kids[rp].Attr[key] == "" {
				run.Kids[rp].Attr[key] = value
			}
		}
		for _, prop := range defaults.Kids {
			if !hasChild(run.Kids[rp], prop.Name) {
				run.Kids[rp].Kids = append(run.Kids[rp].Kids, prop)
			}
		}
	}
}

func hasChild(n node, name string) bool {
	for _, child := range n.Kids {
		if child.Name == name {
			return true
		}
	}
	return false
}
