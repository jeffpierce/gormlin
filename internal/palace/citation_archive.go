// ported from gormlin-app internal/palace/citation_archive.go @ db473fe6225d9a91db429be4e9971df576db17d7
//
// Ports unchanged (contracts/catalog/palace-port-manifest.v1.md §5): the
// archive marker is set from Memory.IsArchived during the rebuild (the View
// includes archived rows) instead of arriving through a MemoryArchived hook
// call; postings are retained and only read visibility changes.
package palace

// citation_archive.go — archive state and read visibility for citation
// sources.

// SetArchived records whether src is archived without changing either posting
// direction. Archived postings remain available for rebuilds and for callers
// that explicitly request them.
func (ci *CitationIndex) SetArchived(src MemoryRef, archived bool) {
	ci.mu.Lock()
	defer ci.mu.Unlock()

	if archived {
		if ci.archived == nil {
			ci.archived = make(map[MemoryRef]bool)
		}
		ci.archived[src] = true
		return
	}

	delete(ci.archived, src)
}

// IsArchivedSource reports whether src has an archive marker.
func (ci *CitationIndex) IsArchivedSource(src MemoryRef) bool {
	ci.mu.RLock()
	defer ci.mu.RUnlock()

	return ci.archived[src]
}

// visible applies the archive filter for citation queries.
func (ci *CitationIndex) visible(src MemoryRef, opts CitationQueryOptions) bool {
	ci.mu.RLock()
	defer ci.mu.RUnlock()

	return ci.visibleLocked(src, opts)
}

// visibleLocked is visible for callers that already hold ci.mu.RLock, used
// while walking postings under that read lock.
func (ci *CitationIndex) visibleLocked(src MemoryRef, opts CitationQueryOptions) bool {
	return opts.IncludeArchived || !ci.archived[src]
}
