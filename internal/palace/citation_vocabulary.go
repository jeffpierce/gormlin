package palace

import (
	"context"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Citation recognition uses only names visible to this call. The same exact,
// sorted vocabulary is part of the cached build identity, so two faces with
// equal source scopes cannot reuse each other's broader recognition results.
// An added catalog database also invalidates an older vocabulary without
// requiring a write to any source memory.
func citationVisibleVocabulary(ctx context.Context, source ProjectionSource) ([]string, error) {
	names, err := source.DatabaseNames(ctx)
	if err != nil {
		return nil, err
	}
	visible := make([]string, 0, len(names))
	for _, name := range names {
		if seam.PalaceVisible(ctx, name) {
			visible = append(visible, name)
		}
	}
	sort.Strings(visible)
	return visible, nil
}

// The retained vocabulary is part of this build, so include its strings in
// the existing projection retention accounting before publishing the build.
func citationBuildFootprint(result citationRebuildResult, vocabulary []string) (entries, approxBytes int) {
	entries, approxBytes = citationFootprintSize(result)
	entries += len(vocabulary)
	for _, name := range vocabulary {
		approxBytes += len(name) + 16
	}
	return entries, approxBytes
}
