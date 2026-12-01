package office

import "log/slog"

// overrideBodyPr applies a slide's own bodyPr over the one inherited from the
// layout/master: every slide attribute wins, every slide child replaces the
// inherited child of the same name, and the mutually exclusive autofit choices
// (noAutofit, normAutofit, spAutoFit) replace each other.
func overrideBodyPr(dst *node, src node) {
	if len(src.Attr) == 0 && len(src.Kids) == 0 {
		return
	}
	if dst.Attr == nil {
		dst.Attr = map[string]string{}
	}
	for key, value := range src.Attr {
		dst.Attr[key] = value
	}
	for _, child := range src.Kids {
		kept := dst.Kids[:0:0]
		for _, existing := range dst.Kids {
			if existing.Name != child.Name && !(isAutofitProperty(existing.Name) && isAutofitProperty(child.Name)) {
				kept = append(kept, existing)
			}
		}
		dst.Kids = append(kept, child)
	}
	slog.Debug("office presentation slide body properties override layout", "module", "artifactpreview.office", "attribute_count", len(src.Attr), "property_count", len(src.Kids))
}

func isAutofitProperty(name string) bool {
	return name == "noAutofit" || name == "normAutofit" || name == "spAutoFit"
}
