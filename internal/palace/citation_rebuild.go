// ported from gormlin-app internal/palace/citation_rebuild.go @ db473fe6225d9a91db429be4e9971df576db17d7
//
// Divergences (contracts/catalog/palace-citations.v1.md "Identity", "Lifetime";
// palace-port-manifest.v1.md §5): the deterministic walk ports — ascending
// memory ID (already the order View.EachMemory yields), ResolveRefs per
// memory, local versus cross split, per-database drift then cross drift,
// stats last. Replaced wholesale: dm.ListDBs() enumeration becomes the
// caller's named ViewSet scope; dm.rebuildEngine/GetEngine/Load become
// AcquireViews, already done by the caller and handed in all-or-nothing
// (ruling 7); the CitationApply branch, the phantom cleanup
// (SourcesWithoutMemory/RemoveMemory) and mode selection are removed, so the
// only mode is the quarry's dry run — a whole-view rebuild cannot produce a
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
// membership to tell the two apart (ruling: palace-citations.v1.md,
// "Identity", "A reference to a catalogued database outside scope is
// reported out_of_scope").
package palace

import (
	"context"
	"sort"
)

// citationRebuildResult is what one RebuildSet pass produces. resolved answers
// "does this exact posting's target currently exist", per posting, for the
// query layer's per-posting resolved flag (palace-citations.v1.md, "Wire
// shape"); ResolveRefs only yields the aggregate Resolved/Dangling split
// inside one memory's walk, so this map is this file's own addition to carry
// that answer forward into the published index.
type citationRebuildResult struct {
	index        *CitationIndex
	resolved     map[CitationPosting]bool
	perDB        []CitationDrift // sorted by Database
	desiredCross []CitationPosting
	stats        CitationStats
}

// rebuildCitations walks every database in views, in ascending memory-ID
// order within each, deriving citation postings from the current memory
// text. It never writes: this is the quarry's dry run, and v1's only mode.
func rebuildCitations(ctx context.Context, vocabulary []string, views ViewSet) (citationRebuildResult, error) {
	names := append([]string(nil), views.Databases()...)
	sort.Strings(names)

	knownDBs := make(map[string]bool, len(vocabulary))
	for _, name := range vocabulary {
		knownDBs[name] = true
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

	index := newCitationIndex()
	resolvedPostings := make(map[CitationPosting]bool)
	desiredLocal := make(map[string]map[int64][]MemoryRef, len(names))
	desiredCross := make([]CitationPosting, 0)
	totals := ResolveTotals{}

	for _, name := range names {
		desiredLocal[name] = make(map[int64][]MemoryRef)
		view, ok := views.View(name)
		if !ok {
			return citationRebuildResult{}, projectionUnavailable("A named Palace database in the citation scope is unavailable.", CauseProjectionUnavailable)
		}
		walkErr := view.EachMemory(ctx, func(memory Memory) bool {
			src := MemoryRef{Database: name, ID: memory.ID}
			result := ResolveRefs(src, memory.Subject, memory.Content, knownDBs, exists)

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

			targets := make([]MemoryRef, 0, len(result.Resolved)+len(result.Dangling))
			targets = append(targets, result.Resolved...)
			targets = append(targets, result.Dangling...)
			index.SetForward(src, targets)
			index.SetArchived(src, memory.IsArchived)

			local := make([]MemoryRef, 0, len(result.Resolved))
			for _, target := range result.Resolved {
				if target.Database == name {
					local = append(local, target)
				} else {
					desiredCross = append(desiredCross, CitationPosting{Source: src, Target: target})
				}
			}
			desiredLocal[name][memory.ID] = local
			return true
		})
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
	return citationRebuildResult{index: index, resolved: resolvedPostings, perDB: perDB,
		desiredCross: append([]CitationPosting(nil), desiredCross...), stats: stats}, nil
}
