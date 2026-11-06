package main

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/ms365mcp"
)

// newMS365Preset composes the Teams MCP preset. node and npm are looked up at
// action time, after the login-shell environment capture has finished (a macOS
// GUI app's launchd PATH lacks Homebrew); the hook waits for it and names where
// PATH came from.
func newMS365Preset(ctx context.Context, d windowDeps, log *slog.Logger) *ms365mcp.Manager {
	manager := ms365mcp.NewManager(ctx, d.cfg.DataRoot, log)
	manager.SetEnvironmentSource(func() string {
		status := d.environment.WaitInitial()
		if status.State == "skipped" {
			return "process environment (login shell capture is macOS only)"
		}
		source := fmt.Sprintf("login shell environment (%s", status.State)
		if status.Late {
			source += ", applied late"
		}
		if status.Shell != "" {
			source += ", shell " + status.Shell
		}
		return source + ")"
	})
	return manager
}
