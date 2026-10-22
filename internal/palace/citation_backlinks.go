// ported from gormlin-app internal/palace/citation_backlinks.go @ db473fe6225d9a91db429be4e9971df576db17d7
//
// Ports as-is (contracts/catalog/palace-port-manifest.v1.md §5): database-then-
// ID sort independent of insertion order, archive filter via visibleLocked,
// Limit applied to the page only while the count stays complete. The resolved
// flag per posting is added by the query layer in citation_projection.go,
// which is the one place that still has the built index's forward map to
// check a backlink's own posting against; Backlinks here still returns bare
// MemoryRef values, unchanged.
package palace

import "sort"

// Backlinks returns the sources whose text cites target. Results are sorted
// independently of posting insertion order and are detached from the index.
func (ci *CitationIndex) Backlinks(target MemoryRef, opts CitationQueryOptions) []MemoryRef {
	ci.mu.RLock()
	defer ci.mu.RUnlock()

	sources := ci.backlinks[target]
	if len(sources) == 0 {
		return nil
	}

	visible := make([]MemoryRef, 0, len(sources))
	for _, source := range sources {
		if ci.visibleLocked(source, opts) {
			visible = append(visible, source)
		}
	}
	if len(visible) == 0 {
		return nil
	}

	sort.Slice(visible, func(i, j int) bool {
		if visible[i].Database != visible[j].Database {
			return visible[i].Database < visible[j].Database
		}
		return visible[i].ID < visible[j].ID
	})

	if opts.Limit > 0 && opts.Limit < len(visible) {
		visible = visible[:opts.Limit]
	}
	return visible
}

// BacklinkCount returns the number of visible sources citing target. Limit is
// intentionally not applied: a count describes the complete visible posting
// set, while Backlinks applies Limit to the returned page.
func (ci *CitationIndex) BacklinkCount(target MemoryRef, opts CitationQueryOptions) int {
	ci.mu.RLock()
	defer ci.mu.RUnlock()

	count := 0
	for _, source := range ci.backlinks[target] {
		if ci.visibleLocked(source, opts) {
			count++
		}
	}
	return count
}
