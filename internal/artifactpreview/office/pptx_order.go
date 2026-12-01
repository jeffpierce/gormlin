package office

import (
	"log/slog"
	"path"
	"sort"
	"strings"
)

const officeDocumentRelationships = "officedocument/2006/relationships"

// pptSlideParts returns the slide parts to render, in presentation order.
// When presentation.xml has an sldIdLst, that list is authoritative: entries
// are resolved through their r:id relationship, entries without a relationship
// or part are skipped (and logged), and slide parts the list does not name are
// never rendered. Only a presentation without an sldIdLst falls back to
// slideN.xml filename order, as does a list that resolves to no slide part at\n// all (a damaged list; logged at INFO with a receipt).
func pptSlideParts(z *archive) []string {
	available := map[string]bool{}
	for name := range z.entries {
		if strings.HasPrefix(name, "ppt/slides/slide") && strings.HasSuffix(name, ".xml") {
			available[name] = true
		}
	}
	if raw := z.entries["ppt/presentation.xml"]; len(raw) > 0 {
		if root, err := readNode(raw); err == nil {
			if list := root.child("sldIdLst"); list.Name != "" {
				if listed := pptListedSlideParts(z, list, available); len(listed) > 0 || len(available) == 0 {
					return listed
				}
				slog.Info("office presentation slide list resolved no slide; rendering slide parts in filename order", "module", "artifactpreview.office", "slide_parts", len(available), "cause", "sldIdLst resolved no slide part", "receipt", true)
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

func pptListedSlideParts(z *archive, list node, available map[string]bool) []string {
	rels, err := relationshipsFor(z, "ppt/presentation.xml")
	if err != nil {
		slog.Info("office presentation slide list ignored", "module", "artifactpreview.office", "cause", err.Error(), "receipt", true)
		return nil
	}
	ordered := []string{}
	seen := map[string]bool{}
	for i, entry := range list.Kids {
		if entry.Name != "sldId" {
			continue
		}
		rid := entry.attrNS("id", officeDocumentRelationships)
		rel, ok := rels[rid]
		if !ok || rel.Mode == "External" {
			slog.Info("office presentation slide entry skipped", "module", "artifactpreview.office", "index", i, "relationship_id", rid, "cause", "no internal relationship", "receipt", true)
			continue
		}
		part := resolvePart("ppt/presentation.xml", rel.Target)
		if strings.HasPrefix(rel.Target, "/") {
			part = path.Clean(strings.TrimPrefix(rel.Target, "/"))
		}
		if !available[part] {
			slog.Info("office presentation slide entry skipped", "module", "artifactpreview.office", "index", i, "relationship_id", rid, "part", part, "cause", "no slide part", "receipt", true)
			continue
		}
		if seen[part] {
			continue
		}
		seen[part] = true
		ordered = append(ordered, part)
	}
	return ordered
}
