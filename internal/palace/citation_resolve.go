// ported from gormlin-app internal/palace/citation_resolve.go @ db473fe6225d9a91db429be4e9971df576db17d7
//
// Ports verbatim (contracts/catalog/palace-port-manifest.v1.md §5): Subject
// then Content, dedup across both, self-refs counted and excluded, resolved
// versus dangling split. The exists callback is satisfied by Memory(id) on
// the sibling View inside the caller's ViewSet in citation_rebuild.go, rather
// than Engine.Exists, which makes the quarry's dm.mu/ci.mu deadlock
// unwriteable because a View needs no lock at all. ResolveRefs itself does not
// know about ViewSet scope: citation_rebuild.go's exists callback answers
// false for a ref outside scope, which lands it in Dangling here, and
// citation_rebuild.go reclassifies that slice into true Dangling versus
// OutOfScope afterward (palace-citations.v1.md, "Identity").
package palace

// ResolveRefs extracts the references written in a memory's subject and
// content, then separates existing targets from well-formed dangling ones.
// Extraction stays delegated to ExtractMemoryRefs so its known-database
// anchoring, URL-authority filter, and per-input first-seen order remain the
// single source of truth.
func ResolveRefs(
	src MemoryRef,
	subject, content string,
	knownDBs map[string]bool,
	exists func(MemoryRef) bool,
) ResolvedRefs {
	result := ResolvedRefs{Source: src}
	seen := make(map[MemoryRef]struct{})

	classify := func(ref MemoryRef) {
		if _, alreadySeen := seen[ref]; alreadySeen {
			return
		}
		seen[ref] = struct{}{}

		if ref == src {
			result.SelfRefs++
			return
		}
		if exists != nil && exists(ref) {
			result.Resolved = append(result.Resolved, ref)
			return
		}
		result.Dangling = append(result.Dangling, ref)
	}

	for _, ref := range ExtractMemoryRefs(subject, knownDBs) {
		classify(ref)
	}
	for _, ref := range ExtractMemoryRefs(content, knownDBs) {
		classify(ref)
	}

	return result
}
