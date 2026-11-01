package main

import (
	"context"
	"fmt"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/mcpclient"
	"github.com/jeffpierce/gormlin/internal/sandbox/container"
	"github.com/jeffpierce/gormlin/internal/seam"
	toolsexec "github.com/jeffpierce/gormlin/internal/tools/exec"
)

var (
	containerManagerOnce sync.Once
	containerManager     *container.Manager
)

// sharedContainerManager is the one container runtime detector: the job
// launcher and the exec tool must agree on it. The first caller probes docker
// and podman at boot; each probe is bounded.
func sharedContainerManager(log *slog.Logger) *container.Manager {
	containerManagerOnce.Do(func() {
		containerManager = container.NewManager(log)
		containerManager.Refresh(context.Background())
	})
	return containerManager
}

// execContainerMode is the exec side of the sandbox mode switch, reading the
// calling agent's Security.Sandboxes and Security.Egress entries live.
func execContainerMode(authority *config.Authority, log *slog.Logger) *toolsexec.ContainerMode {
	if authority == nil {
		return nil
	}
	return &toolsexec.ContainerMode{
		Manager: sharedContainerManager(log),
		Select: func(_ context.Context, agent string) (seam.AgentSandbox, seam.EgressMode) {
			security := authority.Current().Config.Security
			var sandbox seam.AgentSandbox
			var egress seam.EgressMode
			for _, entry := range security.Sandboxes {
				if entry.Agent == agent {
					sandbox = entry
				}
			}
			for _, entry := range security.Egress {
				if entry.Agent == agent {
					egress = entry.Mode
				}
			}
			return sandbox, egress
		},
	}
}

// mcpContainerMode runs a stdio MCP server in a container when Security.Sandboxes
// has an entry for the agent id "mcp:<server name>" in SandboxContainer mode.
// MCP servers are shared by agents, so the entry names the server. The mount
// is the server's working_directory.
func mcpContainerMode(authority *config.Authority, log *slog.Logger) *mcpclient.StdioContainer {
	if authority == nil {
		return nil
	}
	return &mcpclient.StdioContainer{
		Manager: sharedContainerManager(log),
		Select: func(_ context.Context, cfg seam.MCPServerConfig) (container.Request, bool, error) {
			security := authority.Current().Config.Security
			var req container.Request
			selected := false
			for _, entry := range security.Sandboxes {
				if entry.Agent == "mcp:"+cfg.Name && entry.Mode == seam.SandboxContainer {
					req.Sandbox, selected = entry, true
				}
			}
			if !selected {
				return req, false, nil
			}
			for _, entry := range security.Egress {
				if entry.Agent == "mcp:"+cfg.Name {
					req.Egress = entry.Mode
				}
			}
			if cfg.WorkingDirectory == "" {
				return req, true, fmt.Errorf("a container sandbox needs the server's working_directory to mount")
			}
			req.Workspace, req.Workdir = cfg.WorkingDirectory, cfg.WorkingDirectory
			return req, true, nil
		},
	}
}
