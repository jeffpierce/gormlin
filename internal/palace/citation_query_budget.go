package palace

import "context"

// The immutable index can be inspected without copying it; reserve for the
// detached sort/page before asking the index to allocate the copy.
func reserveCitationQueryRefs(ctx context.Context, lease *citationLease, index *CitationIndex, ref MemoryRef, forward bool) error {
	index.mu.RLock()
	var refs []MemoryRef
	if forward {
		refs = index.forward[ref]
	} else {
		refs = index.backlinks[ref]
	}
	index.mu.RUnlock()
	for _, item := range refs {
		if len(item.Database) > (ProjectionMaxRetainedBytes-256)/4 {
			return citationBoundExceeded()
		}
		if err := lease.reserve(ctx, 2, 256+len(item.Database)*4); err != nil {
			return err
		}
	}
	return nil
}
