package config

import (
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestContextCompactionDefaultsAndExplicitZeroValues(t *testing.T) {
	legacy := Defaults()
	legacy.ContextCompaction = nil
	upgraded, err := validateSnapshot(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := *upgraded.ContextCompaction, seam.DefaultContextCompactionSettings(); got != want {
		t.Fatalf("legacy context compaction policy = %+v, want %+v", got, want)
	}

	explicit := seam.DefaultContextCompactionSettings()
	explicit.BlorpReserveTokens = 0
	explicit.WindowMarginFraction = 0
	legacy.ContextCompaction = &explicit
	upgraded, err = validateSnapshot(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if got := *upgraded.ContextCompaction; got != explicit {
		t.Fatalf("explicit zero reserve/margin were changed: %+v", got)
	}
}

func TestContextCompactionSettingsValidation(t *testing.T) {
	valid := seam.DefaultContextCompactionSettings()
	invalid := []seam.ContextCompactionSettings{
		{BlorpReserveTokens: -1, WindowMarginFraction: .1, WarnAt: .9, HardAt: 1},
		{BlorpReserveTokens: 1, WindowMarginFraction: -0.1, WarnAt: .9, HardAt: 1},
		{BlorpReserveTokens: 1, WindowMarginFraction: .1, WarnAt: 1.01, HardAt: 1},
		{BlorpReserveTokens: 1, WindowMarginFraction: .1, WarnAt: .9, HardAt: 0},
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("default policy should be valid: %v", err)
	}
	for i, policy := range invalid {
		if err := policy.Validate(); err == nil {
			t.Errorf("invalid policy %d unexpectedly passed validation", i)
		}
	}
}

func TestContextCompactionBootstrapSeedValue(t *testing.T) {
	policy := seam.DefaultContextCompactionSettings()
	policy.BlorpReserveTokens = 0
	policy.WindowMarginFraction = 0
	raw, err := json.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	if got := canonicalFileKey("context_compaction"); got != "contextCompaction" {
		t.Fatalf("bootstrap key canonicalized to %q", got)
	}
	seeded, _, err := applyOneFileValue(Defaults(), seam.ConfigFileValue{Key: "contextCompaction", Value: raw})
	if err != nil {
		t.Fatal(err)
	}
	if got := *seeded.ContextCompaction; got != policy {
		t.Fatalf("bootstrap context compaction policy = %+v, want %+v", got, policy)
	}
}
