// ported from the earlier implementation.
//
// Divergences: the deterministic walk ports — ascending
// memory ID (already the order View.EachMemory yields), ResolveRefs per
// memory, local versus cross split, per-database drift then cross drift,
// stats last. Replaced wholesale: dm.ListDBs() enumeration becomes the
// caller's named ViewSet scope; dm.rebuildEngine/GetEngine/Load become
// AcquireViews, already done by the caller and handed in all-or-nothing;
// the CitationApply branch, the phantom cleanup
// (SourcesWithoutMemory/RemoveMemory) and mode selection are removed, so the
// only mode is the earlier dry run — a whole-view rebuild cannot produce a
// phantom source, so that class of defect is structurally absent rather than
// reimplemented. Bound checks (2,000,000 entries, 64 MiB) are the seam's own
// and are enforced by the caller (citation_projection.go) after this walk
// returns, not trimmed here.
//
// New in this port: the Dangling-versus-OutOfScope split ResolveRefs cannot
// make on its own, because it only sees a bool exists() answer. A ref whose
// database is not in the caller's ViewSet answers exists()=false the same as
// a ref whose database IS in scope but whose id is absent, so this file
// re-examines each Dangling ref's Database against the ViewSet's own
// membership to tell the two apart (a reference to a catalogued database
// outside scope is reported out_of_scope).
package palace

import (
	"context"
	"sort"
)

// citationRebuildResult is what one RebuildSet pass produces. resolved answers
// "does this exact posting's target currently exist", per posting, for the
// query layer's per-posting resolved flag;
// ResolveRefs only yields the aggregate Resolved/Dangling split
// inside one memory's walk, so this map is this file's own addition to carry
// that answer forward into the published index.
type citationRebuildResult struct {
	index        *CitationIndex
	resolved     map[CitationPosting]bool
	present      map[MemoryRef]struct{}
	perDB        []CitationDrift // sorted by Database
	desiredCross []CitationPosting
	stats        CitationStats
}

// rebuildCitations walks every database in views, in ascending memory-ID
// order within each, deriving citation postings from the current memory
// text. It never writes: this is the earlier dry run, and v1's only mode.
func rebuildCitations(ctx context.Context, vocabulary []string, views ViewSet, lease *citationLease) (citationRebuildResult, error) {
	names := append([]string(nil), views.Databases()...)
	sort.Strings(names)

	matcherLease := lease.p.newCitationLease()
	defer matcherLease.release()
	matcher, err := newCitationMatcher(ctx, vocabulary, func(entries, bytes int) error { return matcherLease.reserve(ctx, entries, bytes) })
	if err != nil {
		return citationRebuildResult{}, err
	}

	inScope := make(map[string]bool, len(names))
	for _, name := range names {
		inScope[name] = true
	}

	exists := func(ref MemoryRef) bool {
		view, ok := views.View(ref.Database)
		if !ok {
			return false
		}
		_, found := view.Memory(ref.ID)
		return found
	}

	// Reserve reconciliation's edge maps and drift slices before walking them.
	for _, name := range names {
		view, ok := views.View(name)
		if !ok {
			return citationRebuildResult{}, projectionUnavailable("A named Palace database in the citation scope is unavailable.", CauseProjectionUnavailable)
		}
		if err := lease.reserveScaled(ctx, view.EdgeCount(), 2, 256); err != nil {
			return citationRebuildResult{}, err
		}
	}
	index := newCitationIndex()
	resolvedPostings := make(map[CitationPosting]bool)
	present := make(map[MemoryRef]struct{})
	desiredLocal := make(map[string]map[int64][]MemoryRef, len(names))
	desiredCross := make([]CitationPosting, 0)
	totals := ResolveTotals{}

	for _, name := range names {
		desiredLocal[name] = make(map[int64][]MemoryRef)
		view, ok := views.View(name)
		if !ok {
			return citationRebuildResult{}, projectionUnavailable("A named Palace database in the citation scope is unavailable.", CauseProjectionUnavailable)
		}
		var budgetErr error
		walkErr := view.EachMemory(ctx, func(memory Memory) bool {
			if err := ctx.Err(); err != nil {
				budgetErr = err
				return false
			}
			scratch := lease.p.newCitationLease()
			defer scratch.release()
			src := MemoryRef{Database: name, ID: memory.ID}
			result, ordered, err := resolveCitationWithMatcher(ctx, matcher, src, memory.Subject, memory.Content, exists, scratch)
			if err != nil {
				budgetErr = err
				return false
			}
			if len(name) > (ProjectionMaxRetainedBytes-512)/8 {
				budgetErr = citationBoundExceeded()
				return false
			}
			if err := lease.reserve(ctx, 8, 512+len(name)*8); err != nil {
				budgetErr = err
				return false
			}
			for _, ref := range ordered {
				if len(ref.Database) > (ProjectionMaxRetainedBytes-768-len(name)*8)/8 {
					budgetErr = citationBoundExceeded()
					return false
				}
				if err := lease.reserve(ctx, 8, 768+len(ref.Database)*8+len(name)*8); err != nil {
					budgetErr = err
					return false
				}
			}
			present[src] = struct{}{}

			for _, target := range result.Resolved {
				resolvedPostings[CitationPosting{Source: src, Target: target}] = true
			}
			for _, ref := range result.Dangling {
				resolvedPostings[CitationPosting{Source: src, Target: ref}] = false
				if inScope[ref.Database] {
					totals.Dangling++
				} else {
					totals.OutOfScope++
				}
			}
			totals.SelfRefsSkipped += result.SelfRefs

			index.SetForward(src, ordered)
			index.SetArchived(src, memory.IsArchived)

			local := make([]MemoryRef, 0, len(result.Resolved))
			for _, target := range result.Resolved {
				if memory.IsArchived {
					break // an archived source keeps no stored citation edges (citation_edges_plan.go)
				}
				if target.Database == name {
					local = append(local, target)
				} else {
					desiredCross = append(desiredCross, CitationPosting{Source: src, Target: target})
				}
			}
			desiredLocal[name][memory.ID] = local
			return true
		})
		if budgetErr != nil {
			return citationRebuildResult{}, budgetErr
		}
		if walkErr != nil {
			return citationRebuildResult{}, walkErr
		}
	}

	perDB := make([]CitationDrift, 0, len(names))
	for _, name := range names {
		view, _ := views.View(name)
		drift, err := reconcileLocalCitations(ctx, name, view, desiredLocal[name])
		if err != nil {
			return citationRebuildResult{}, err
		}
		perDB = append(perDB, drift)
	}
	stats := index.Stats(totals, CitationQuarantineNotObserved)
	return citationRebuildResult{index: index, resolved: resolvedPostings, present: present, perDB: perDB,
		desiredCross: append([]CitationPosting(nil), desiredCross...), stats: stats}, nil
}
