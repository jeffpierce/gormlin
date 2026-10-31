package config

import "log/slog"

// followOpenedRoot makes the saved paths follow the data root settings.json was
// opened from. The opened root is the one authority for where the profile
// lives; a saved DataRoot naming another folder (a copied or moved profile)
// would otherwise send logs, transcripts, caches and the Palace back to the old
// folder. Derived paths follow the root and explicit overrides stay
// (WithDataRoot). changed reports whether the caller must persist the result.
func followOpenedRoot(saved, seed Config, log *slog.Logger) (Config, bool) {
	if sameConfigPath(saved.DataRoot, seed.DataRoot) && sameConfigPath(saved.BootstrapConfigPath, seed.BootstrapConfigPath) {
		return saved, false
	}
	next := saved.WithDataRoot(seed.DataRoot)
	next.BootstrapConfigPath = seed.BootstrapConfigPath
	log.Info("saved paths follow the opened data root", "module", "config", "receipt", true,
		"saved_data_root", saved.DataRoot, "data_root", next.DataRoot,
		"memory_dir", next.MemoryDatabaseDirectory, "shell_udf", next.ShellUDF)
	return next, true
}
