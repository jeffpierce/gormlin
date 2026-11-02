package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/appdata"
	"github.com/jeffpierce/gormlin/internal/config"
)

type bootProfile struct {
	root    string
	options config.InitialSeedOptions
}

// A normal fresh launch has an empty desired graph. Explicit bootstrap files
// and existing durable configuration still take precedence over this seed.
func prepareBootProfile(ctx context.Context, flags cliFlags, log *slog.Logger) (bootProfile, error) {
	profile := bootProfile{root: flags.dataRoot, options: config.InitialSeedOptions{FreshEmptyProviders: true}}
	if profile.root == "" {
		var err error
		profile.root, err = appdata.DefaultRoot()
		if err != nil {
			return profile, err
		}
	}
	// A profile is copied only from an explicit --adopt-profile-from; nothing is
	// probed for on a default launch.
	source := flags.adoptProfileFrom
	if source == "" {
		return profile, nil
	}
	source, err := filepath.Abs(filepath.Clean(source))
	if err != nil {
		return profile, fmt.Errorf("resolve profile copy source: %w", err)
	}
	info, err := os.Stat(source)
	if err != nil {
		return profile, fmt.Errorf("inspect profile copy source: %w", err)
	}
	if !info.IsDir() {
		return profile, fmt.Errorf("profile copy source is not a directory: %s", source)
	}
	// The source folder is copied whole; its settings.json is read when the
	// copy opens, so nothing in it is located or parsed here.
	receipt, err := appdata.Adopt(ctx, appdata.Options{SourceRoot: source, TargetRoot: profile.root})
	if err != nil {
		return profile, fmt.Errorf("copy existing profile: %w", err)
	}
	log.Info("profile adoption observed", "module", "config", "receipt", true,
		"outcome", receipt.Outcome, "source", receipt.SourceRoot,
		"target", receipt.TargetRoot, "files", receipt.FileCount,
		"bytes", receipt.ByteCount)
	if receipt.Outcome == "copied" || receipt.Outcome == "recovered_interrupted_target" {
		profile.options.ProfileRelocation = &config.ProfileRelocation{OwnerIdentity: "gormlin.boot.profile.v1",
			SourceRoot: receipt.SourceRoot, TargetRoot: receipt.TargetRoot, AdoptionReceipt: receipt}
	}
	return profile, nil
}
