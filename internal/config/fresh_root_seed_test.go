package config

import (
	"log/slog"
	"testing"
)

// A fresh data root must pass the snapshot validation the boot runs; an empty
// default tier stopped every first boot at stage=config-authority (2026-11-02).
func TestFreshDataRootSeedPassesSnapshotValidation(t *testing.T) {
	seeded, _, err := SeedWithOptions(Flags{DataRoot: t.TempDir()}, InitialSeedOptions{}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := validateSnapshot(seeded); err != nil {
		t.Fatalf("fresh seed refused at boot: %v", err)
	}
}
