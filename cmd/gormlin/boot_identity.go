package main

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/singleinstance"
)

// Resolve once before logs, homes, settings migration, or Palace can write.
// Seed only reads bootstrap input and embedded catalogs; the durable authority
// is deliberately opened later, under the claim for this captured identity.
func resolveBootConfig(flags cliFlags, profile bootProfile, log *slog.Logger) (config.Config, []config.Source, error) {
	cfg, sources, err := config.SeedWithOptions(config.Flags{
		DataRoot: flags.dataRoot, DataRootSource: flags.dataRootSource(), Debug: flags.debug, DebugSet: flags.debugSet, LogLevel: flags.logLevel, LogLevelSet: flags.logLevelSet,
	}, profile.options, log)
	if err != nil {
		return cfg, sources, err
	}
	if profile.options.ProfileRelocation != nil {
		cfg, err = config.RelocateProfilePaths(cfg, profile.options.ProfileRelocation)
		if err != nil {
			return cfg, sources, err
		}
	}
	root, err := singleinstance.ResolveRoot(cfg.DataRoot)
	if err != nil {
		return cfg, sources, err
	}
	cfg = cfg.WithDataRoot(root)
	for i := range sources {
		switch sources[i].Field {
		case "DataRoot":
			sources[i].Value = cfg.DataRoot
		case "ShellUDF":
			sources[i].Value = cfg.ShellUDF
		case "MemoryDatabaseDirectory":
			sources[i].Value = cfg.MemoryDatabaseDirectory
		}
	}
	return cfg, sources, nil
}

func effectiveDataRootSource(sources []config.Source) string {
	for _, source := range sources {
		if source.Field == "DataRoot" {
			return source.From
		}
	}
	return "unavailable"
}
