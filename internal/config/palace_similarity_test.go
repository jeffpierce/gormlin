package config

// palace_similarity_test.go — targeted regression for the `palace.similarity` field
// (ruling 38). Two of these protect a WRONG ANSWER rather than a crash, which is why
// they are here: a stored NaN threshold admits nothing while reporting itself as a
// configured number, and a revision written before this field existed decodes as an
// all-zero policy whose zero threshold admits every pair.

import (
	"math"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The ruled defaults, asserted value by value against the four catalog rows, because a
// drift here changes what every fresh install's similarity projection admits.
func TestDefaultPalaceSimilarityIsTheCatalogsDefaults(t *testing.T) {
	policy := DefaultPalaceSimilarity()
	if policy.Threshold != 0.60 {
		t.Errorf("threshold = %v, want FLD-PALACE-SIMILARITY-THRESHOLD's 0.6", policy.Threshold)
	}
	if policy.TopK != 10 {
		t.Errorf("top_k = %d, want FLD-PALACE-SIMILARITY-TOP-K's 10", policy.TopK)
	}
	if policy.Margin != 0 {
		t.Errorf("margin = %v, want FLD-PALACE-SIMILARITY-MARGIN's 0", policy.Margin)
	}
	if policy.RequireReciprocal {
		t.Error("require_reciprocal must default false")
	}
	if Defaults().PalaceSimilarity != policy {
		t.Errorf("Defaults().PalaceSimilarity = %+v, want %+v", Defaults().PalaceSimilarity, policy)
	}
}

func TestPalaceSimilarityRefusesAnInadmissiblePolicy(t *testing.T) {
	for _, row := range []struct {
		name   string
		policy seam.PalaceSimilarityPolicy
	}{
		{"threshold below zero", seam.PalaceSimilarityPolicy{Threshold: -0.1}},
		{"threshold above one", seam.PalaceSimilarityPolicy{Threshold: 1.1}},
		{"threshold NaN", seam.PalaceSimilarityPolicy{Threshold: math.NaN()}},
		{"margin below zero", seam.PalaceSimilarityPolicy{Margin: -0.5}},
		{"margin NaN", seam.PalaceSimilarityPolicy{Margin: math.NaN()}},
		{"margin infinite", seam.PalaceSimilarityPolicy{Margin: math.Inf(1)}},
		{"negative top_k", seam.PalaceSimilarityPolicy{TopK: -1}},
		{"top_k past the bound", seam.PalaceSimilarityPolicy{TopK: palaceSimilarityMaxTopK + 1}},
	} {
		t.Run(row.name, func(t *testing.T) {
			if err := validatePalaceSimilarity(row.policy); err == nil {
				t.Fatalf("%s was admitted", row.name)
			}
			if _, err := applyPalaceSimilarityPatch(Defaults(), row.policy); err == nil {
				t.Fatalf("%s was applied", row.name)
			}
		})
	}
}

// The admissible edge cases ARE admitted, or the bounds would refuse selections the
// catalog rows describe as valid: a zero threshold, a zero top-K ("retain nothing") and
// a threshold of exactly 1 are all real instructions.
func TestPalaceSimilarityAdmitsItsEdgeCases(t *testing.T) {
	for _, policy := range []seam.PalaceSimilarityPolicy{
		{Threshold: 0, TopK: 0},
		{Threshold: 1, TopK: palaceSimilarityMaxTopK},
		{Threshold: 0.5, TopK: 3, Margin: 0.02, RequireReciprocal: true},
	} {
		if err := validatePalaceSimilarity(policy); err != nil {
			t.Errorf("%+v was refused: %v", policy, err)
		}
	}
}

// A patch is a WHOLE-VALUE swap, not a per-knob merge, because the projection rebuilds
// under all four at once.
func TestPalaceSimilarityPatchSwapsTheWholePolicy(t *testing.T) {
	want := seam.PalaceSimilarityPolicy{Threshold: 0.9, TopK: 2, Margin: 0.05, RequireReciprocal: true}
	cfg, err := applyPalaceSimilarityPatch(Defaults(), want)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PalaceSimilarity != want {
		t.Fatalf("the applied policy = %+v, want %+v", cfg.PalaceSimilarity, want)
	}
}

// A revision written before this field existed decodes as the ZERO policy, whose zero
// threshold admits every pair and whose zero top-K retains none of them. validateSnapshot
// upgrades it to the ruled default while reading, exactly as it does BrowserHomepage. An
// EXPLICIT non-default policy must survive the same read untouched.
func TestValidateSnapshotUpgradesAZeroSimilarityPolicyAndKeepsAnExplicitOne(t *testing.T) {
	stale := Defaults()
	stale.PalaceSimilarity = seam.PalaceSimilarityPolicy{}
	upgraded, err := validateSnapshot(stale)
	if err != nil {
		t.Fatal(err)
	}
	if upgraded.PalaceSimilarity != DefaultPalaceSimilarity() {
		t.Fatalf("a pre-field revision read back as %+v, want the ruled default %+v",
			upgraded.PalaceSimilarity, DefaultPalaceSimilarity())
	}

	explicit := Defaults()
	explicit.PalaceSimilarity = seam.PalaceSimilarityPolicy{Threshold: 0.75, TopK: 4}
	kept, err := validateSnapshot(explicit)
	if err != nil {
		t.Fatal(err)
	}
	if kept.PalaceSimilarity != explicit.PalaceSimilarity {
		t.Fatalf("an explicit policy was overwritten: %+v", kept.PalaceSimilarity)
	}
}

// An unchanged policy is not an edit: a refresh that read one as a change would cost the
// operator a whole-corpus rebuild once per refresh.
func TestPalaceSimilarityChangedComparesEveryKnob(t *testing.T) {
	base := DefaultPalaceSimilarity()
	if PalaceSimilarityChanged(base, DefaultPalaceSimilarity()) {
		t.Error("an identical policy read as an edit")
	}
	for _, edited := range []seam.PalaceSimilarityPolicy{
		{Threshold: 0.61, TopK: base.TopK},
		{Threshold: base.Threshold, TopK: base.TopK + 1},
		{Threshold: base.Threshold, TopK: base.TopK, Margin: 0.01},
		{Threshold: base.Threshold, TopK: base.TopK, RequireReciprocal: true},
	} {
		if !PalaceSimilarityChanged(base, edited) {
			t.Errorf("%+v read as unchanged against the default", edited)
		}
	}
}
