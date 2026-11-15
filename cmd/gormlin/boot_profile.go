package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/appdata"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/singleinstance"
)

type bootProfile struct {
	root     string
	instance *singleinstance.Holder // target claim retained across adoption publication
	options  config.InitialSeedOptions
	// adoption is the --adopt-profile-from receipt, nil without the flag.
	// Adoption runs before the log file opens; reportProfileAdoption writes it.
	adoption *appdata.Receipt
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
	profile.root, err = singleinstance.ResolveRoot(profile.root)
	if err != nil {
		return profile, err
	}
	if flags.noWindow {
		profile.instance, err = singleinstance.AcquireWriter(profile.root, log)
	} else {
		profile.instance, err = singleinstance.Acquire(profile.root, log)
	}
	if err != nil {
		return profile, fmt.Errorf("claim profile adoption target: %w", err)
	}
	if !profile.instance.Primary() {
		_ = profile.instance.Close()
		return profile, fmt.Errorf("profile adoption target ownership unavailable (root_key %s, role %s)", profile.instance.Names().Key, profile.instance.Role())
	}
	// The source folder is copied whole; its settings.json is read when the
	// copy opens, so nothing in it is located or parsed here.
	receipt, err := appdata.Adopt(ctx, appdata.Options{SourceRoot: source, TargetRoot: profile.root, Ownership: profile.instance})
	if err != nil {
		_ = profile.instance.Close()
		return profile, fmt.Errorf("copy existing profile: %w", err)
	}
	profile.adoption = &receipt
	if receipt.Outcome == "copied" || receipt.Outcome == "recovered_interrupted_target" {
		profile.options.ProfileRelocation = &config.ProfileRelocation{OwnerIdentity: "gormlin.boot.profile.v1",
			SourceRoot: receipt.SourceRoot, TargetRoot: receipt.TargetRoot, AdoptionReceipt: receipt}
	}
	return profile, nil
}

// reportProfileAdoption writes the adoption receipt. Boot calls it once the
// file sink is open, or with the early logger on the exits before that. A
// target that already held a profile is a WARN: nothing was copied and the
// launch runs on the profile already there.
func reportProfileAdoption(log *slog.Logger, profile bootProfile) {
	r := profile.adoption
	if r == nil {
		return
	}
	args := []any{"module", "config", "receipt", true, "outcome", r.Outcome, "source", r.SourceRoot,
		"target", r.TargetRoot, "files", r.FileCount, "bytes", r.ByteCount}
	if r.Outcome == "target_exists" || r.Outcome == "target_initialized" {
		log.Warn("profile adoption observed", append(args, "effect", "requested_profile_not_copied")...)
		return
	}
	log.Info("profile adoption observed", args...)
}
