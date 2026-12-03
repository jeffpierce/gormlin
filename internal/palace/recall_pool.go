package palace

// Provenance: ported from the earlier implementation (2026-09-21). Named split of
// recall_options.go for the 300-line file limit, by stage rather than by line
// count: this file is STAGE 2, the candidate pool — the record-selection
// predicate and the one View walk that applies it. recall_options.go keeps stage
// 0 (admission) and recall_arms.go the stage-4 arm adapters. The file name
// follows the earlier implementation's split of its recall file. Same header, same seam adaptation and same
// divergences as recall_options.go.
//
// Adaptation at the type seam: Engine/AllMemories/*Memory become View and
// EachMemory in ascending ID order over Memory values; the pool is
// map[int64]Memory plus the ascending-ID []Memory the corpus artifacts rebuild
// from. RecallOptions is seam.RecallOptions and is never redeclared here
// — RecallPoolFilter below is the pool predicate's own parameter, not
// a second copy of the request shape, and its documentation says so.
//
// divergences:
//   - the archived+foundational exception at recall_v2.go:201 is not
//     ported; the explicit archive filter of
//     semantic retrieval wins, so a foundational memory the
//     operator archived stays out of an active-only pool and comes back under
//     archive=archived or archive=all.
//   - recallSingleFilterDense is not ported: DenseCandidates (recall_dense.go)
//     already takes the stage-2 pool and truncates to the arm bound, so the
//     earlier second pass over *Memory pointers has nothing left to filter.
//   - MemoryType, Project, InstanceID, Subject, Tag and MinFoundational are
//     ported into the predicate exactly as the contract's stage 2 states them,
//     but seam.RecallOptions (the sole request shape) exposes none
//     of them, so on the wire they are always unset. Recorded as a request to
//     that file's owner rather than silently dropped from the predicate.

import (
	"context"
	"path"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RecallPoolFilter is the stage-2 candidate-pool predicate's parameter. It is
// deliberately not seam.RecallOptions and must never be treated as a second
// declaration of it: it carries only the record-selection fields
// the contract's stage 2 names, already normalized, and nothing about limits,
// graph gates or the wire.
//
// Archive is one of the three seam.PalaceRecallArchive* values, normalized by
// recallNormalize before it gets here.
type RecallPoolFilter struct {
	Archive         string
	MemoryType      string
	Project         string
	InstanceID      string
	Subject         string
	Tag             string
	MinFoundational *bool
}

// recallPoolMatches is the ported pool predicate, with exactly one stated
// change: an archived memory is dropped unless archived records were
// requested. The earlier implementation kept an archived memory when it was
// foundational; this port drops that branch so this surface and the
// semantic surface agree on what "active" means.
func recallPoolMatches(memory Memory, filter RecallPoolFilter) bool {
	switch filter.Archive {
	case seam.PalaceRecallArchiveActive:
		if memory.IsArchived {
			return false
		}
	case seam.PalaceRecallArchiveArchived:
		if !memory.IsArchived {
			return false
		}
	}
	if filter.MemoryType != "" {
		matched, err := path.Match(filter.MemoryType, memory.MemoryType)
		if err != nil || !matched {
			return false
		}
	}
	if filter.Project != "" && !recallContains(memory.Project, filter.Project) {
		return false
	}
	if filter.InstanceID != "" && memory.InstanceID != filter.InstanceID {
		return false
	}
	if filter.Tag != "" && !recallContains(memory.Tags, filter.Tag) {
		return false
	}
	if filter.Subject != "" && memory.Subject != filter.Subject {
		return false
	}
	return filter.MinFoundational == nil || !*filter.MinFoundational || memory.Foundational
}

func recallContains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// recallPool is stage 2. It walks memories in ascending ID, keeps those
// passing the predicate, then removes those the derived authority exclusion
// excludes. Exclusion applies to the pool, before any arm runs, so an excluded
// document cannot consume a result slot or reach the gate. Only the derived
// exclusion is consulted: manual archive state is the predicate's business and
// must not be applied twice.
//
// The returned slice is in ascending ID order, which is what makes the corpus
// artifacts rebuilt from it identical across two rebuilds of one Generation.
// Memory values are copied out of the View, so nothing here is held past the
// View's Generation.
func recallPool(ctx context.Context, view View, filter RecallPoolFilter, excluded map[int64]struct{}) (map[int64]Memory, []Memory, int, int, error) {
	pool := make(map[int64]Memory, view.MemoryCount())
	ordered := make([]Memory, 0, view.MemoryCount())
	scanned, excludedCount := 0, 0
	err := view.EachMemory(ctx, func(memory Memory) bool {
		scanned++
		if !recallPoolMatches(memory, filter) {
			return true
		}
		if _, hidden := excluded[memory.ID]; hidden {
			excludedCount++
			return true
		}
		pool[memory.ID] = memory
		ordered = append(ordered, memory)
		return true
	})
	if err != nil {
		return nil, nil, scanned, excludedCount, err
	}
	if 2*len(pool) < scanned {
		// A narrow pool (archive=archived, a filter) gets a table sized for its
		// members: the hint sized one for the whole database, which a
		// retained corpus would keep and the budget would not count (by the
		// layout recall_corpus_footprint.go models, ~1.1 MB per narrow pool
		// at 30,000 memories).
		compact := make(map[int64]Memory, len(pool))
		for id, memory := range pool {
			compact[id] = memory
		}
		pool = compact
	}
	return pool, ordered, scanned, excludedCount, nil
}
