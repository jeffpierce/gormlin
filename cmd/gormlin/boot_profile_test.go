package main

import (
	"context"
	"crypto/sha256"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/ledger"
)

// Protects the joined boot path from opening a new empty canonical database
// when the copied profile's active ledger exists only at its durable custom path.
func TestBootProfileRelocatesDurableCustomLedgerAcrossRestart(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	source := filepath.Join(t.TempDir(), "source")
	target := filepath.Join(t.TempDir(), "target")
	if err := os.MkdirAll(source, 0o700); err != nil {
		t.Fatal(err)
	}
	options := config.InitialSeedOptions{FreshEmptyProviders: true}
	seed, _, err := config.SeedWithOptions(config.Flags{DataRoot: source}, options, log)
	if err != nil {
		t.Fatal(err)
	}
	seed.LedgerPath = filepath.Join(source, "custom", "active.sqlite")
	sourceDB, err := ledger.Open(ctx, seed.LedgerPath, log)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := sourceDB.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	authority, err := config.OpenAuthorityWithOptions(ctx, sourceDB, seed, options, log)
	if err != nil {
		t.Fatal(err)
	}
	authority.Close()
	if err := sourceDB.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(seed.LedgerPath)
	if err != nil {
		t.Fatal(err)
	}
	flags := cliFlags{dataRoot: target, adoptProfileFrom: source}
	var copyID string
	for pass := 0; pass < 2; pass++ {
		profile, err := prepareBootProfile(ctx, flags, log)
		if err != nil || profile.options.ProfileRelocation == nil {
			t.Fatalf("prepare pass %d: %+v %v", pass, profile, err)
		}
		proof := profile.options.ProfileRelocation.AdoptionReceipt
		if pass == 0 {
			copyID = proof.CopyID
		} else if proof.CopyID != copyID || proof.Outcome != "recovered_published_copy" {
			t.Fatalf("restart lost copied profile: %+v", proof)
		}
		cfg, _, err := config.SeedWithOptions(config.Flags{DataRoot: target}, profile.options, log)
		if err != nil {
			t.Fatal(err)
		}
		cfg, err = config.RelocateProfilePaths(cfg, profile.options.ProfileRelocation)
		if err != nil {
			t.Fatal(err)
		}
		cfg.LedgerPath = filepath.Join(proof.TargetRoot, proof.TargetLedgerRelative)
		if cfg.LedgerPath != filepath.Join(target, "custom", "active.sqlite") {
			t.Fatalf("boot chose a different ledger: %s", cfg.LedgerPath)
		}
		db, err := ledger.Open(ctx, cfg.LedgerPath, log)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := db.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
		opened, _, stop, err := openLiveConfig(ctx, db, cfg, flags, profile.options, log, diag.New())
		if err != nil {
			t.Fatal(err)
		}
		got := opened.Current()
		if got.Revision != 2 || got.Config.DataRoot != target || got.Config.LedgerPath != cfg.LedgerPath {
			t.Fatalf("boot relocation pass %d: %+v", pass, got)
		}
		var actions int
		read, err := db.BeginRead(ctx)
		if err != nil {
			t.Fatal(err)
		}
		err = read.QueryRow(ctx, "SELECT COUNT(*) FROM configuration_actions WHERE source='appdata.relocation'").Scan(&actions)
		_ = read.Close()
		if err != nil || actions != 1 {
			t.Fatalf("relocation actions: %d %v", actions, err)
		}
		stop()
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
	after, err := os.ReadFile(seed.LedgerPath)
	if err != nil || sha256.Sum256(before) != sha256.Sum256(after) {
		t.Fatalf("source main database changed: %v", err)
	}
}
