// The exists callback answers only for its caller's borrowed ViewSet. The
// resolver itself cannot distinguish a missing target from an unchecked
// database outside the scope; the caller classifies the absent targets.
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
