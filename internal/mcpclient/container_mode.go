package mcpclient

import (
	"context"
	"fmt"
	"sort"
	"sync/atomic"

	"github.com/jeffpierce/gormlin/internal/sandbox/container"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// StdioContainer is the MCP side of the sandbox mode switch. Select returns
// the container request (sandbox, egress, mount) for a stdio server that the
// operator opted into a container, or false to run it on the host.
type StdioContainer struct {
	Manager *container.Manager
	Select  func(ctx context.Context, cfg seam.MCPServerConfig) (container.Request, bool, error)
}

var stdioContainer atomic.Pointer[StdioContainer]

// SetStdioContainer installs the mode switch at composition; nil clears it.
func SetStdioContainer(mode *StdioContainer) { stdioContainer.Store(mode) }

// containerLaunch builds the container launch for a stdio server, or reports
// ok=false when it runs on the host. A selected server whose runtime or image
// is missing is an error, never a host run.
func containerLaunch(ctx context.Context, cfg seam.MCPServerConfig, hostEnv []string) (container.Launch, bool, error) {
	mode := stdioContainer.Load()
	if mode == nil {
		return container.Launch{}, false, nil
	}
	req, selected, err := mode.Select(ctx, cfg)
	if err != nil {
		return container.Launch{}, false, fmt.Errorf("container sandbox for MCP server %q: %w", cfg.Name, err)
	}
	if !selected {
		return container.Launch{}, false, nil
	}
	req.Argv = append([]string{cfg.Command}, cfg.Arguments...)
	req.Interactive = true
	req.HostEnv = hostEnv
	names := map[string]struct{}{}
	for name := range cfg.Environment {
		names[name] = struct{}{}
	}
	for name := range cfg.EnvironmentFrom {
		names[name] = struct{}{}
	}
	for name := range names {
		req.PassEnv = append(req.PassEnv, name)
	}
	sort.Strings(req.PassEnv)
	launch, err := mode.Manager.Wrap(ctx, req)
	if err != nil {
		return container.Launch{}, false, fmt.Errorf("MCP server %q: %w", cfg.Name, err)
	}
	return launch, true, nil
}
