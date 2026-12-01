package office

import "strings"

func inheritMasterTxStyle(shape, txStyles node, key string) node {
	kind := strings.SplitN(key, "/", 2)[0]
	styleName := "otherStyle"
	if kind == "title" || kind == "ctrTitle" {
		styleName = "titleStyle"
	} else if kind == "body" || kind == "subTitle" {
		styleName = "bodyStyle"
	}
	style := txStyles.child(styleName)
	defaults := findNodes(style, "defRPr")
	levels := findNodes(style, "lvl1pPr")
	if len(levels) > 0 && len(findNodes(levels[0], "defRPr")) > 0 {
		defaults = findNodes(levels[0], "defRPr")
	}
	if len(defaults) == 0 {
		return shape
	}
	return mergeTextDefaults(shape, defaults[0])
}

func mergeTextDefaults(shape node, defaults node) node {
	for pi := range shape.Kids {
		if shape.Kids[pi].Name != "txBody" {
			continue
		}
		body := &shape.Kids[pi]
		for qi := range body.Kids {
			p := &body.Kids[qi]
			if p.Name != "p" {
				continue
			}
			pprIndex := -1
			for i := range p.Kids {
				if p.Kids[i].Name == "pPr" {
					pprIndex = i
					break
				}
			}
			if pprIndex < 0 {
				p.Kids = append(p.Kids, node{Name: "pPr", Attr: map[string]string{}})
				pprIndex = len(p.Kids) - 1
			}
			ppr := &p.Kids[pprIndex]
			if ppr.Attr == nil {
				ppr.Attr = map[string]string{}
			}
			for key, value := range defaults.Attr {
				if ppr.Attr[key] == "" {
					ppr.Attr[key] = value
				}
			}
			if !hasChild(*ppr, "defRPr") {
				ppr.Kids = append(ppr.Kids, defaults)
			}
			for ri := range p.Kids {
				run := &p.Kids[ri]
				if run.Name != "r" && run.Name != "fld" {
					continue
				}
				rp := -1
				for i := range run.Kids {
					if run.Kids[i].Name == "rPr" {
						rp = i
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
	}
	return shape
}

func hasChild(n node, name string) bool {
	for _, child := range n.Kids {
		if child.Name == name {
			return true
		}
	}
	return false
}
