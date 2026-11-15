// ported from the earlier implementation.
//
// Divergence: SetForward loses its rev time.Time parameter and its
// stale/equal-revision early returns, and returns nothing instead of
// (CitationDelta, error): it is a
// build-time insert made once per source inside one RebuildSet call, under the
// projection's own publish lock, taken only after the ViewSet has already been
// read with no Store lock held. There is no second, out-of-order writer to
// race against, so there is nothing to detect as stale. citationForwardNormalizeRefs
// and the backlink inverse remains authoritative. The redundant add-side
// fan-in scan is removed: normalized forward membership proves uniqueness.
package palace

// SetForward replaces the desired citations for src and keeps backlinks as
// the exact inverse of the forward postings.
func (ci *CitationIndex) SetForward(src MemoryRef, refs []MemoryRef) {
	ci.mu.Lock()
	defer ci.mu.Unlock()

	if ci.forward == nil {
		ci.forward = make(map[MemoryRef][]MemoryRef)
	}
	if ci.backlinks == nil {
		ci.backlinks = make(map[MemoryRef][]MemoryRef)
	}

	next := citationForwardNormalizeRefs(src, refs)
	previous := ci.forward[src]
	previousSet := make(map[MemoryRef]struct{}, len(previous))
	for _, target := range previous {
		previousSet[target] = struct{}{}
	}
	nextSet := make(map[MemoryRef]struct{}, len(next))
	for _, target := range next {
		nextSet[target] = struct{}{}
	}
	for _, target := range previous {
		if _, remains := nextSet[target]; !remains {
			ci.citationForwardRemoveBacklinkLocked(target, src)
		}
	}
	for _, target := range next {
		if _, existed := previousSet[target]; !existed {
			ci.citationForwardAddBacklinkLocked(target, src)
		}
	}

	if len(next) == 0 {
		delete(ci.forward, src)
	} else {
		stored := make([]MemoryRef, len(next))
		copy(stored, next)
		ci.forward[src] = stored
	}
}

// Forward returns a detached copy so callers cannot mutate the index without
// taking its lock or update backlinks through SetForward.
func (ci *CitationIndex) Forward(src MemoryRef) []MemoryRef {
	ci.mu.RLock()
	defer ci.mu.RUnlock()

	refs, ok := ci.forward[src]
	if !ok {
		return nil
	}
	copyOfRefs := make([]MemoryRef, len(refs))
	copy(copyOfRefs, refs)
	return copyOfRefs
}

func citationForwardNormalizeRefs(src MemoryRef, refs []MemoryRef) []MemoryRef {
	seen := make(map[MemoryRef]struct{}, len(refs))
	normalized := make([]MemoryRef, 0, len(refs))
	for _, target := range refs {
		if target == src {
			continue
		}
		if _, duplicate := seen[target]; duplicate {
			continue
		}
		seen[target] = struct{}{}
		normalized = append(normalized, target)
	}
	return normalized
}

func (ci *CitationIndex) citationForwardAddBacklinkLocked(target, src MemoryRef) {
	// SetForward deduplicates next and only calls this when target was absent
	// from this source's previous forward set. By the inverse invariant this
	// pair cannot already be in backlinks, so no fan-in scan is necessary.
	ci.backlinks[target] = append(ci.backlinks[target], src)
}

func (ci *CitationIndex) citationForwardRemoveBacklinkLocked(target, src MemoryRef) {
	sources, ok := ci.backlinks[target]
	if !ok {
		return
	}

	kept := sources[:0]
	for _, existing := range sources {
		if existing != src {
			kept = append(kept, existing)
		}
	}
	if len(kept) == 0 {
		delete(ci.backlinks, target)
		return
	}
	ci.backlinks[target] = kept
}
