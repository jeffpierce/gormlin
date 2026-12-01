package office

import "log/slog"

// mergedPlaceholder is a layout placeholder with its master placeholder already
// merged in. It is read-only once cached: every slide that inherits it copies
// only the few nodes its own merge writes to (see pptLayoutPlaceholder).
type mergedPlaceholder struct {
	shape    node
	styleKey string
	found    bool
}

// layoutPlaceholder returns the merged layout+master placeholder for key,
// building it once per (layout, master, key) for the whole archive instead of
// deep-cloning the layout and master shapes for every slide placeholder.
func layoutPlaceholder(z *archive, layoutPart, masterPart, key string) mergedPlaceholder {
	cacheKey := layoutPart + "\x00" + masterPart + "\x00" + key
	if m, ok := z.layoutMerges[cacheKey]; ok {
		return m
	}
	if z.layoutMerges == nil {
		z.layoutMerges = make(map[string]mergedPlaceholder)
	}
	m := buildLayoutPlaceholder(z, layoutPart, masterPart, key)
	z.layoutMerges[cacheKey] = m
	z.layoutMergeBuilds++
	slog.Debug("office presentation layout placeholder merged", "module", "artifactpreview.office", "layout", layoutPart, "master", masterPart, "key", key, "found", m.found)
	return m
}

func buildLayoutPlaceholder(z *archive, layoutPart, masterPart, key string) mergedPlaceholder {
	if layoutPart == "" || len(z.entries[layoutPart]) == 0 {
		return mergedPlaceholder{}
	}
	layoutRoot, err := parsePPTPart(z, layoutPart)
	if err != nil {
		return mergedPlaceholder{}
	}
	layoutShape := matchingPlaceholder(pptShapeTree(layoutRoot).Kids, key)
	if layoutShape == nil {
		return mergedPlaceholder{}
	}
	// Parsed parts are cached and shared by every slide: merge into clones only.
	merged := cloneNode(*layoutShape)
	styleKey := key
	if masterPart != "" {
		if masterRoot, e := parsePPTPart(z, masterPart); e == nil {
			if masterShape := matchingPlaceholder(pptShapeTree(masterRoot).Kids, key); masterShape != nil {
				merged = inheritMasterPlaceholder(merged, cloneNode(*masterShape))
				if k := placeholderKey(*masterShape); k != "" {
					styleKey = k
				}
			}
		}
	}
	return mergedPlaceholder{shape: merged, styleKey: styleKey, found: true}
}
