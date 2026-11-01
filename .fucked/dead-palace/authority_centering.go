// ported from gormlin-app internal/palace/centering.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// Ported, resolving contradiction 7 against palace-recall.v1.md's "not ported":
// the centroid computation lands with this owner
// (contracts/catalog/palace-port-manifest.v1.md, section 4,
// "centering.go -> authority_centering.go").
//
// seam adaptation: Engine.recallCentroid read e.centroid, a field the Engine
// maintained as it wrote vectors. W has no such field: the centroid is computed
// over View.EachVector in ONE pinned cohort, stamped with that View's Generation,
// and never persisted. EachVector already yields only finite vectors in the named
// cohort and yields the archived flag with each one (ruling 5), so an archived row
// is filtered in the scan rather than through a Memory lookup per candidate.
//
// WHY IT EXISTS, AND WHY IT IS OFF. The quarry's measurements are unchanged and
// still the reason this is opt-in: corpus-centered cosine made the VECTOR ARM
// measurably better (raw 0.1890 -> centered 0.2278, +20.5%) and the FUSED SYSTEM
// measurably worse (raw 0.0972 -> centered 0.0810, -16.7%) over the same 347
// hand-labelled non-circular pairs, because the quarry's max() keyword merge
// divided the best keyword hit by itself and won the top slot on 90.8% of queries
// with or without centering. W replaced that merge with reciprocal-rank fusion
// (recall_fusion.go), so the fused number has to be re-measured on W's own path
// before centering is turned on anywhere; until then this file is a computation
// with no recall caller.
//
// SCOPE. Centering changes the numeric scale of every vector score, so every
// absolute floor calibrated against the raw scale is deliberately excluded:
// recall's dense arm stays raw and uncentered (palace-authority-maintenance.v1.md),
// and so do similarity's stored strengths, the whiff floors and the index
// coverage counts. This owner centers only its own reads.
//
// divergences:
//   - CenteringEnabled and SetCentering are DROPPED, not ported: the contract
//     admits "no package-level mutable centering switch ... because it is not
//     snapshot state", and a plain unlocked bool read by every concurrent recall
//     was a data race the quarry could only survive by forbidding live edits.
//     The enable bit and the configuration revision it was read at travel in
//     CenteringPolicy, supplied by the caller at operation start, which is what
//     makes a live config edit a discard-and-rebuild through BuiltUnder
//     (ruling 4) instead of a restart-only flag.
//   - RecallOptions.RawSimilarity is not consulted here. RecallOptions lives in
//     internal/seam/palace_recall.go and is owned by the recall leaf (ruling 34);
//     this owner never reads a recall option, and the caller decides whether to
//     center by not asking for a centroid.
//
// Tests not carried: centering_test.go, centroid_test.go and
// centroid_staleness_probe_test.go build a locked quarry *Engine and assert
// through e.centroid / e.recallCentroid / SetCentering, none of which port — not
// carried, covered by authority_centering_test.go, which asserts the same
// centroid, cohort-confinement, archived-exclusion and empty-cohort rules at
// value level over a View. anisotropy_probe_test.go is not carried either: it is
// an opt-in measurement that reads the LIVE palace store off disk
// (%APPDATA%\Gormlin\dbs), asserts nothing, and cannot run under this project's
// no-live-profile rule — not carried, no W counterpart needed, and never deleted
// from the quarry.
package palace

import (
	"context"
	"math"
)

// CenteringPolicy is the non-snapshot input a centered read is taken under: the
// enable bit and the configuration revision it was read at. It is supplied by the
// caller at operation start, which is what lets a live config edit discard a
// stamped centroid through BuiltUnder.ConfigRevision rather than silently change
// the scale of an already-published score.
type CenteringPolicy struct {
	Enabled        bool
	ConfigRevision uint64
}

// AuthorityCentroid is the derived corpus centroid for one Generation and one
// pinned cohort. It is derived state: stamped, never persisted, and never a
// stored claim. Vectors is how many vectors it averaged and Dimensions their
// common length; a centroid over zero vectors has a nil Centroid, which is how
// "this cohort is empty" stays distinguishable from "the centroid is the origin".
type AuthorityCentroid struct {
	Generation Generation
	Cohort     VectorCohort
	BuiltUnder BuiltUnder
	Vectors    int
	Archived   int
	Dimensions int
	Centroid   []float32
	Norm       float64
}

// Present reports whether this centroid can center anything. An absent centroid
// is the whole opt-out mechanism: a caller handed one makes its read
// byte-identical to its uncentered behaviour.
func (c AuthorityCentroid) Present() bool { return len(c.Centroid) > 0 && c.Vectors > 0 }

// ComputeAuthorityCentroid averages every usable vector in cohort over view and
// returns the stamped centroid. Archived rows are excluded: the centroid is the
// centre of the corpus a read scores against, and a manually archived memory is
// not in that corpus. A vector whose length disagrees with the first one seen is
// skipped rather than averaged into a shorter or longer accumulator, because two
// dimensionalities in one cohort is a cohort defect, not an averaging problem.
//
// Disabled policy returns an absent centroid with no scan at all, so the opt-out
// costs nothing.
func ComputeAuthorityCentroid(ctx context.Context, view View, cohort VectorCohort, policy CenteringPolicy) (AuthorityCentroid, error) {
	if view == nil {
		return AuthorityCentroid{}, projectionUnavailable(
			"The Palace centering computation has no view to read.", CauseProjectionUnavailable)
	}
	built := AuthorityCentroid{
		Generation: view.Generation(),
		Cohort:     cohort,
		BuiltUnder: BuiltUnder{Cohort: cohort, ConfigRevision: policy.ConfigRevision},
	}
	if !policy.Enabled {
		return built, nil
	}

	var sum []float64
	err := view.EachVector(ctx, cohort, func(_ int64, vector []float32, archived bool) bool {
		if archived {
			built.Archived++
			return true
		}
		if len(vector) == 0 {
			return true
		}
		if sum == nil {
			sum = make([]float64, len(vector))
			built.Dimensions = len(vector)
		}
		if len(vector) != built.Dimensions {
			return true
		}
		for index, value := range vector {
			sum[index] += float64(value)
		}
		built.Vectors++
		return true
	})
	if err != nil {
		return AuthorityCentroid{}, err
	}
	if built.Vectors == 0 || sum == nil {
		built.Dimensions = 0
		return built, nil
	}

	centroid := make([]float32, len(sum))
	squares := 0.0
	for index, total := range sum {
		mean := total / float64(built.Vectors)
		centroid[index] = float32(mean)
		squares += mean * mean
	}
	built.Centroid, built.Norm = centroid, math.Sqrt(squares)
	return built, nil
}

// CenterVector returns v - centroid as a freshly allocated slice, or v unchanged
// when the centroid is absent or a different length. Returning the input unchanged
// rather than refusing is what keeps an absent centroid an exact no-op.
//
// No explicit renormalization: a cosine divides by BOTH operands' L2 norms, so
// centering then taking the cosine is identical to centering, rescaling each
// vector to unit length, and taking the dot product.
func CenterVector(v []float32, centroid []float32) []float32 {
	if len(centroid) == 0 || len(v) != len(centroid) {
		return v
	}
	out := make([]float32, len(v))
	for i := range v {
		out[i] = v[i] - centroid[i]
	}
	return out
}

// Center applies this centroid to v. It is the method form of CenterVector so a
// caller holding a stamped centroid never has to reach into its Centroid field.
func (c AuthorityCentroid) Center(v []float32) []float32 {
	if !c.Present() {
		return v
	}
	return CenterVector(v, c.Centroid)
}
