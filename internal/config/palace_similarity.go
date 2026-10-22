package config

// palace_similarity.go — the `palace.similarity` configuration field: its
// default, its validation and its live-apply path.
//
// W-native; no quarry provenance header. The quarry's nearest equivalent is
// AutolinkConfig{LinkThreshold, SuggestThreshold} (quarry
// internal/config/schema.go:493-501), which tunes an autolink WRITER — a
// suggestion store this v1 does not have (rulings, "Gaps vs area 6" item 6:
// "autolink/suggestion store: out of v1"). Nothing is lifted: these four knobs
// are a read-only projection's admission policy, not a write threshold.
//
// Named split of internal/config/config.go and control.go at the field
// boundary, the same shape palace_tool_face.go takes, for CLAUDE.md's 300-line
// bound.
//
// Authority. Ruling 38: "Similarity knobs are config fields under
// `palace.similarity` in config-field-catalog.v1.json; the similarity leaf adds
// them." The four catalog rows (FLD-PALACE-SIMILARITY-THRESHOLD, -TOP-K,
// -MARGIN, -REQUIRE-RECIPROCAL) already state the ruled shape and the defaults;
// this file is the Go field those rows described as not_yet_landed, and landing
// it is what lets cmd/gormlin/palace_similarity.go's SimilarityPolicyReader stop
// returning a contract default and read a configured selection.
//
// The stored type is seam.PalaceSimilarityPolicy, which is already the wire
// shape a similarity reply carries its policy in
// (internal/seam/palace_similarity.go:70-77). One authoritative definition: a
// second struct with the same four fields would let a reply's policy and the
// stored policy drift in field order, JSON name or units.
//
// What this file does NOT decide. Whether a live edit discards built state is
// the projection's (internal/palace/similarity_service.go's ensureFreshness
// compares BuiltUnder.ConfigRevision, which is the prerequisite the catalog rows
// name). This file owns the stored value: its default, whether an edit is
// admissible, and that an applied edit is a whole-value swap.

import (
	"fmt"
	"math"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The ruled defaults, copied from the four catalog rows, which took them from
// the quarry's live DefaultAutoLinkThreshold and autoLinkTopK. A ported state
// therefore contains what the quarry's index contained.
const (
	defaultPalaceSimilarityThreshold         = 0.60
	defaultPalaceSimilarityTopK              = 10
	defaultPalaceSimilarityMargin            = 0.0
	defaultPalaceSimilarityRequireReciprocal = false
)

// palaceSimilarityMaxTopK bounds the stored top-K. It is not the projection's
// candidate cap — that is internal/palace's similarityMaxCohortVectors, 8,000
// per database — but the retained-neighbors-per-source bound, at the same order
// as the seam's own page bound (100) so a stored value cannot ask one source to
// retain more neighbors than any reader will ever page through.
const palaceSimilarityMaxTopK = 100

// DefaultPalaceSimilarity returns the ruled default policy.
func DefaultPalaceSimilarity() seam.PalaceSimilarityPolicy {
	return seam.PalaceSimilarityPolicy{
		Threshold:         defaultPalaceSimilarityThreshold,
		TopK:              defaultPalaceSimilarityTopK,
		Margin:            defaultPalaceSimilarityMargin,
		RequireReciprocal: defaultPalaceSimilarityRequireReciprocal,
	}
}

// validatePalaceSimilarity admits or refuses one stored/edited selection. Each
// bound is the catalog row's own stated type: threshold is a float in [0,1],
// top_k an integer >= 0, margin a float >= 0, require_reciprocal a boolean.
//
// NaN is refused explicitly rather than left to the range comparisons, which
// every NaN passes by being false in both directions: a stored NaN threshold
// would admit nothing and report itself as a configured number.
func validatePalaceSimilarity(policy seam.PalaceSimilarityPolicy) error {
	if math.IsNaN(policy.Threshold) || policy.Threshold < 0 || policy.Threshold > 1 {
		return fmt.Errorf("palace.similarity.threshold must be a number from 0 to 1")
	}
	if math.IsNaN(policy.Margin) || policy.Margin < 0 || math.IsInf(policy.Margin, 0) {
		return fmt.Errorf("palace.similarity.margin must be a finite number of 0 or more")
	}
	if policy.TopK < 0 || policy.TopK > palaceSimilarityMaxTopK {
		return fmt.Errorf("palace.similarity.top_k must be a whole number from 0 to %d", palaceSimilarityMaxTopK)
	}
	return nil
}

// applyPalaceSimilarityPatch is the whole apply: validate, then swap the value.
// There is no per-knob merge on purpose — the patch carries the complete policy
// (see seam.ConfigPatch.PalaceSimilarity) because the projection rebuilds under
// all four at once.
func applyPalaceSimilarityPatch(c Config, policy seam.PalaceSimilarityPolicy) (Config, error) {
	if err := validatePalaceSimilarity(policy); err != nil {
		return Config{}, invalidPolicy(err.Error())
	}
	c.PalaceSimilarity = policy
	return c, nil
}

// PalaceSimilarityChanged reports whether two selections differ in any knob the
// projection acts on. cmd/gormlin uses it to tell a real live edit from the
// unchanged snapshot a configuration refresh delivers, so an unchanged read
// never costs an operator a whole-corpus rebuild.
func PalaceSimilarityChanged(before, after seam.PalaceSimilarityPolicy) bool {
	return before != after
}
