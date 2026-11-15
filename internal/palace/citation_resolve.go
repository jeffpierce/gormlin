// ported from the earlier implementation.
//
// Ports verbatim: Subject
// then Content, dedup across both, self-refs counted and excluded, resolved
// versus dangling split. The exists callback is satisfied by Memory(id) on
// the sibling View inside the caller's ViewSet in citation_rebuild.go, rather
// than Engine.Exists, which makes the earlier dm.mu/ci.mu deadlock
// unwriteable because a View needs no lock at all. ResolveRefs itself does not
// know about ViewSet scope: citation_rebuild.go's exists callback answers
// false for a ref outside scope, which lands it in Dangling here, and
// citation_rebuild.go reclassifies that slice into true Dangling versus
// OutOfScope afterward.
package palace

import "strings"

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
	result, _ := resolveOrderedRefs(src, subject, content, knownDBs, exists)
	return result
}

func resolveOrderedRefs(src MemoryRef, subject, content string, knownDBs map[string]bool, exists func(MemoryRef) bool) (ResolvedRefs, []MemoryRef) {
	result := ResolvedRefs{Source: src}
	var ordered []MemoryRef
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
		// Matches borrow the full subject/content backing string; retain only
		// the bounded database token beyond this view's lifetime.
		ref.Database = strings.Clone(ref.Database)
		ordered = append(ordered, ref)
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

	return result, ordered
}
