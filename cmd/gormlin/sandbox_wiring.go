package main

import (
	"log/slog"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/sandbox"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// newSandboxConfiner confines agent child processes (exec, background jobs and
// MCP stdio servers). The live authority supplies Security.Sandboxes on every
// launch; without one the boot config is used.
func newSandboxConfiner(authority *config.Authority, cfg config.Config, log *slog.Logger) *sandbox.Confiner {
	security := func() seam.SecurityConfig { return cfg.Security }
	if authority != nil {
		security = func() seam.SecurityConfig { return authority.Current().Config.Security }
	}
	// The tool cache sits in the OS cache folder, outside the data root. Without
	// one, write-limited children are refused with that cause at launch.
	cache := ""
	if base, err := os.UserCacheDir(); err != nil {
		log.Warn("sandbox tool cache folder unavailable", "module", "sandbox", "cause", err.Error())
	} else {
		cache = filepath.Join(base, "gormlin-sandbox-cache")
	}
	return &sandbox.Confiner{Security: security, DataRoot: cfg.DataRoot, CacheRoot: cache, GuardedKeys: projectGuardedKeys(), Log: log}
}
