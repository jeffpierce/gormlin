package main

import (
	"log/slog"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialpaths"
	"github.com/jeffpierce/gormlin/internal/mcpclient"
	"github.com/jeffpierce/gormlin/internal/providerhost"
)

// configuredHostPrograms lists the programs the live configuration makes
// Gormlin start outside the sandbox. A project that holds one is not written in
// Project mode. Programs found on PATH are the boundary's own part.
func configuredHostPrograms(authority *config.Authority, fallback config.Config, log *slog.Logger) func() []credentialpaths.HostProgram {
	return func() []credentialpaths.HostProgram {
		cfg := fallback
		if authority != nil {
			cfg = authority.Current().Config
		}
		var out []credentialpaths.HostProgram
		add := func(name, path string) {
			if filepath.IsAbs(path) {
				out = append(out, credentialpaths.HostProgram{Name: name, Path: path})
			}
		}
		for _, path := range providerhost.CodexPrograms(cfg, log, "project-write-boundary") {
			add("Codex", path)
		}
		for id, path := range cfg.Tools.ExecRuntimes {
			add("the command runtime "+id, path)
		}
		add("your editor", cfg.EditorExecutable)
		for _, server := range cfg.MCPServers {
			out = append(out, mcpclient.HostPrograms(server)...)
		}
		return out
	}
}
