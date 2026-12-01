package office

import "strings"

type numbering struct {
	kind  string
	level int
}

func wordList(p node, nums map[string]numbering, styleNums map[string]string) (string, string) {
	pr := p.child("pPr")
	np := pr.child("numPr")
	numid := np.child("numId").attr("val")
	level := atoi(np.child("ilvl").attr("val"))
	key := ""
	if numid != "" {
		key = numid + ":" + itoa(level)
	} else if style := pr.child("pStyle").attr("val"); style != "" {
		key = styleNums[style]
		if key == "" && (strings.Contains(strings.ToLower(style), "list") || strings.Contains(strings.ToLower(style), "bullet")) {
			if strings.Contains(strings.ToLower(style), "number") || strings.Contains(strings.ToLower(style), "decimal") {
				return "ol", "style:" + style
			}
			return "ul", "style:" + style
		}
	}
	if key != "" {
		tag := "ul"
		if n, ok := nums[key]; ok && n.kind == "number" {
			tag = "ol"
		}
		return tag, key
	}
	return "", ""
}

func parseStyleNumbering(data []byte) map[string]string {
	out := map[string]string{}
	if len(data) == 0 {
		return out
	}
	root, err := readNode(data)
	if err != nil {
		return out
	}
	styles := map[string]node{}
	for _, style := range findNodes(root, "style") {
		if id := style.attr("styleId"); id != "" {
			styles[id] = style
		}
	}
	var resolve func(string, map[string]bool) string
	resolve = func(id string, seen map[string]bool) string {
		if id == "" || seen[id] {
			return ""
		}
		seen[id] = true
		style := styles[id]
		numPr := style.child("pPr").child("numPr")
		if numid := numPr.child("numId").attr("val"); numid != "" {
			return numid + ":" + itoa(atoi(numPr.child("ilvl").attr("val")))
		}
		return resolve(style.child("basedOn").attr("val"), seen)
	}
	for id := range styles {
		if key := resolve(id, map[string]bool{}); key != "" {
			out[id] = key
		}
	}
	return out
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
		numid, aid := n.attr("numId"), n.child("abstractNumId").attr("val")
		for k, v := range abstract {
			if strings.HasPrefix(k, aid+":") {
				out[numid+":"+strings.TrimPrefix(k, aid+":")] = v
			}
		}
	}
	return out
}
