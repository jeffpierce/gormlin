package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"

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
	source := flags.adoptProfileFrom
	explicitSource := source != ""
	if !explicitSource && flags.dataRoot == "" {
		var err error
		source, err = legacyLaunchProfile()
		if err != nil {
			return profile, err
		}
	}
	if source == "" {
		return profile, nil
	}
	source, err := filepath.Abs(filepath.Clean(source))
	if err != nil {
		return profile, fmt.Errorf("resolve profile copy source: %w", err)
	}
	info, err := os.Stat(source)
	if errors.Is(err, os.ErrNotExist) && !explicitSource {
		return profile, nil
	}
	if err != nil {
		return profile, fmt.Errorf("inspect profile copy source: %w", err)
	}
	if !info.IsDir() {
		return profile, fmt.Errorf("profile copy source is not a directory: %s", source)
	}
	sourceConfig, _, err := config.SeedWithOptions(config.Flags{DataRoot: source, DataRootSource: "profile-copy-source"},
		config.InitialSeedOptions{FreshEmptyProviders: true}, log)
	if err != nil {
		return profile, fmt.Errorf("read profile copy source configuration: %w", err)
	}
	sourceConfig, err = config.LocateProfileLedger(ctx, source, sourceConfig)
	if err != nil {
		return profile, fmt.Errorf("locate profile copy source ledger: %w", err)
	}
	receipt, err := appdata.Adopt(ctx, appdata.Options{SourceRoot: source, TargetRoot: profile.root, SourceLedgerPath: sourceConfig.LedgerPath})
	if err != nil {
		return profile, fmt.Errorf("copy existing profile: %w", err)
	}
	log.Info("profile adoption observed", "module", "config", "receipt", true,
		"outcome", receipt.Outcome, "cause", receipt.RecoveryCause, "source", receipt.SourceRoot,
		"target", receipt.TargetRoot, "copy_id", receipt.CopyID, "files", receipt.FileCount,
		"bytes", receipt.ByteCount, "tree_sha256", receipt.TreeSHA256)
	if receipt.Outcome == "copied" || receipt.Outcome == "recovered_interrupted_target" || receipt.Outcome == "recovered_published_copy" {
		if receipt.LedgerBackup != nil {
			profile.options.ProfileRelocation = &config.ProfileRelocation{OwnerIdentity: "gormlin.boot.profile.v1",
				SourceRoot: receipt.SourceRoot, TargetRoot: receipt.TargetRoot, AdoptionReceipt: receipt}
		}
	}
	return profile, nil
}

func legacyLaunchProfile() (string, error) {
	if runtime.GOOS != "windows" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve legacy profile home: %w", err)
		}
		return filepath.Join(home, ".gormlin-clean"), nil
	}
	executable, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("resolve legacy launcher location: %w", err)
	}
	// run-gormlin.cmd and dist/gormlin.exe share one checkout root. Never
	// search sibling repositories or substitute an unrelated user profile.
	checkout := filepath.Dir(filepath.Dir(executable))
	if filepath.Base(filepath.Dir(executable)) != "dist" {
		return "", nil
	}
	return filepath.Join(checkout, ".tmp", "cef-shell-ui-r99"), nil
}
