package office

import (
	"sort"
	"strings"
)

func pptSlideParts(z *archive) []string {
	available := map[string]bool{}
	for name := range z.entries {
		if strings.HasPrefix(name, "ppt/slides/slide") && strings.HasSuffix(name, ".xml") {
			available[name] = true
		}
	}
	if raw := z.entries["ppt/presentation.xml"]; len(raw) > 0 {
		if root, err := readNode(raw); err == nil {
			if rels, e := relationshipsFor(z, "ppt/presentation.xml"); e == nil {
				ordered := []string{}
				for _, id := range root.child("sldIdLst").Kids {
					if rel, ok := rels[id.attr("id")]; ok && rel.Mode != "External" {
						part := resolvePart("ppt/presentation.xml", rel.Target)
						if available[part] {
							ordered = append(ordered, part)
						}
					}
				}
				if len(ordered) > 0 {
					return ordered
				}
			}
		}
	}
	ordered := make([]string, 0, len(available))
	for name := range available {
		ordered = append(ordered, name)
	}
	sort.Slice(ordered, func(i, j int) bool { return slideNumber(ordered[i]) < slideNumber(ordered[j]) })
	return ordered
}
