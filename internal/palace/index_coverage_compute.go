package palace

// index_coverage_compute.go — the ONE rebuild pass behind
// contracts/catalog/palace-index-coverage.v1.md: two walks over one View producing
// every count that projection publishes.
//
// W-native, no quarry file ports into it (manifest section 10).
//
// Named split of internal/palace/index_coverage.go at the compute boundary, for
// CLAUDE.md's 300-line bound. index_coverage.go keeps the projection's state, its
// Projection methods and Read; this file is the counting.
//
// The two passes are not interchangeable and the split makes that visible:
//
//   - EachVector over the PINNED COHORT counts `embedded` and, with the archived
//     flag ruling 5 puts on that pass, `embedded_archived`. It is the only place
//     that knows "in the pinned cohort" and "archived" at once, which is why a
//     cohort-scoped archived count has to be taken here or not at all.
//   - EachMemory over the WHOLE VIEW counts memories, archived, foundational,
//     missing, legacy_unrecorded, non_finite and the other cohorts' populations.
//
// A row already counted by the pinned pass is skipped by the second, so the two
// never double-count one memory.

import (
	"context"
	"sort"
)

// computeIndexCoverage is the one rebuild pass. cohort with an incomplete
// field is treated as "no pinned cohort configured yet": every valid vector
// then falls to legacy_unrecorded or an other cohort, never silently to
// embedded, because an incomplete cohort could never legitimately match one.
func computeIndexCoverage(ctx context.Context, view View, cohort VectorCohort) (indexCoverageCounts, []int64, []int64, error) {
	pinned := cohortComplete(cohort)
	var counts indexCoverageCounts
	if pinned {
		// The archived flag is taken HERE, in the pinned pass, rather than by a
		// Memory lookup per candidate — ruling 5's whole point. It is the one place
		// in this projection that knows both "this vector is in the pinned cohort"
		// and "this memory is archived" at once, which is why cohort-scoped archived
		// coverage has to be counted here or not at all.
		if err := view.EachVector(ctx, cohort, func(_ int64, _ []float32, archived bool) bool {
			counts.Embedded++
			if archived {
				counts.EmbeddedArchived++
			}
			return true
		}); err != nil {
			return indexCoverageCounts{}, nil, nil, err
		}
	}

	otherCohorts := map[VectorCohort]*VectorCohortStat{}
	var missingSample, legacySample []int64
	err := view.EachMemory(ctx, func(memory Memory) bool {
		counts.Memories++
		if memory.IsArchived {
			counts.Archived++
		}
		if memory.Foundational {
			counts.Foundational++
		}
		switch {
		case len(memory.Vector) == 0:
			counts.Missing++
			if len(missingSample) < indexCoverageSampleCap {
				missingSample = append(missingSample, memory.ID)
			}
		case !validEmbeddingVector(memory.Vector):
			counts.NonFinite++
		default:
			mc := storedVectorCohort(memory)
			if pinned && mc == cohort {
				return true // already counted by the EachVector pass above
			}
			if mc.ModelDigest == "" {
				counts.LegacyUnrecorded++
				if len(legacySample) < indexCoverageSampleCap {
					legacySample = append(legacySample, memory.ID)
				}
				return true
			}
			stat := otherCohorts[mc]
			if stat == nil {
				stat = &VectorCohortStat{Cohort: mc}
				otherCohorts[mc] = stat
			}
			stat.Memories++
			if memory.IsArchived {
				stat.Archived++
			}
		}
		return true
	})
	if err != nil {
		return indexCoverageCounts{}, nil, nil, err
	}
	out := make([]VectorCohortStat, 0, len(otherCohorts))
	for _, stat := range otherCohorts {
		out = append(out, *stat)
	}
	sort.Slice(out, func(i, j int) bool { return vectorCohortLess(out[i].Cohort, out[j].Cohort) })
	counts.OtherCohorts = out
	return counts, missingSample, legacySample, nil
}
