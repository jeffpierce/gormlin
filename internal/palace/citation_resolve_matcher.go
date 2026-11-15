package palace

import "context"

// resolveCitationWithMatcher preserves Subject-before-Content order and
// deduplicates across both. Its maps and slices belong to the scratch lease.
func resolveCitationWithMatcher(ctx context.Context, matcher *citationMatcher, src MemoryRef,
	subject, content string, exists func(MemoryRef) bool, scratch *citationLease) (ResolvedRefs, []MemoryRef, error) {
	if err := scratch.reserve(ctx, 1, 256); err != nil {
		return ResolvedRefs{}, nil, err
	}
	result := ResolvedRefs{Source: src}
	var ordered []MemoryRef
	seen := make(map[MemoryRef]struct{})
	for _, text := range []string{subject, content} {
		refs, err := matcher.extract(ctx, text, func(entries, bytes int) error { return scratch.reserve(ctx, entries, bytes) })
		if err != nil {
			return ResolvedRefs{}, nil, err
		}
		for _, ref := range refs {
			if err := ctx.Err(); err != nil {
				return ResolvedRefs{}, nil, err
			}
			if _, ok := seen[ref]; ok {
				continue
			}
			if err := scratch.reserve(ctx, 4, 384); err != nil {
				return ResolvedRefs{}, nil, err
			}
			seen[ref] = struct{}{}
			if ref == src {
				result.SelfRefs++
				continue
			}
			ordered = append(ordered, ref)
			if exists(ref) {
				result.Resolved = append(result.Resolved, ref)
			} else {
				result.Dangling = append(result.Dangling, ref)
			}
		}
	}
	return result, ordered, nil
}
