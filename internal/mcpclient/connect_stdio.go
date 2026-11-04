package mcpclient

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"strings"

	"github.com/jeffpierce/gormlin/internal/procspawn"
	"github.com/jeffpierce/gormlin/internal/sandbox"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// stdioTransport starts a stdio server: in a container when its sandbox field
// says so, otherwise through the OS sandbox with no write limit and the data
// root unreadable. The server is the operator's own choice and keeps its own
// state, so it is never write-limited.
func stdioTransport(ctx context.Context, cfg seam.MCPServerConfig, observer *rawObserver, operationID seam.OpaqueID, generation, revision uint64, log *slog.Logger, confiner *sandbox.Confiner) (mcp.Transport, string, *procspawn.Cmd, func(), error) {
	childEnv, withheld, explicitTargets, explicitSources := resolvedEnvironment(cfg.Environment, cfg.EnvironmentFrom)
	log.InfoContext(ctx, "mcp client stdio child environment credentials withheld",
		"module", "mcp.client", "operation_id", operationID, "server", cfg.Name,
		"generation", generation, "config_revision", revision,
		"decision", "withhold_inherited_credentials",
		"cause", "stdio servers get a minimal environment plus the variables configured for this server",
		"withheld_names", withheld, "explicit_environment_names", explicitTargets,
		"explicit_source_names", explicitSources, "receipt", true)
	if confiner == nil {
		return nil, "", nil, nil, errors.New("sandbox_unavailable")
	}
	// The retired Security.Sandboxes "mcp:<server>" entry would otherwise be
	// ignored silently; the operator moves it onto the server.
	for _, entry := range confiner.Security().Sandboxes {
		if entry.Agent == "mcp:"+cfg.Name {
			return nil, "", nil, nil, fmt.Errorf("sandbox_refused: security sandboxes still holds the retired entry %q; set this server's sandbox on the MCP server itself and remove that entry", entry.Agent)
		}
	}
	if launch, ok, err := containerLaunch(ctx, cfg, runtimeCLIEnv(childEnv)); err != nil {
		return nil, "", nil, nil, err
	} else if ok {
		defer launch.Release()
		command := procspawn.Command(launch.Spec.Executable, launch.Spec.Args...)
		command.Stderr, command.Dir, command.Env = &stderrTail{}, cfg.WorkingDirectory, launch.Spec.Env
		hideConsole(command)
		stop := func() {
			if err := launch.Kill(context.Background()); err != nil {
				log.Warn("mcp client container kill failed", "module", "mcp.client", "server", cfg.Name, "cause", err.Error(), "effect", "container may keep running")
			}
		}
		return &observedTransport{inner: &commandTransport{command: command, stopContainer: stop}, observer: observer}, launch.Spec.Executable, command, nil, nil
	}
	resolved, err := exec.LookPath(cfg.Command)
	if err != nil {
		return nil, "", nil, nil, errors.New("executable_not_found")
	}
	workspace := cfg.WorkingDirectory
	if workspace == "" {
		if workspace, err = os.Getwd(); err != nil {
			return nil, "", nil, nil, fmt.Errorf("sandbox_workspace: %w", err)
		}
	}
	policy := sandbox.Policy{AgentID: "mcp:" + cfg.Name, Mode: seam.SandboxOS, Full: true, Workspace: workspace}
	if cfg.Sandbox != nil {
		policy.Mode, policy.Image = cfg.Sandbox.Mode, cfg.Sandbox.Image
	}
	confined, err := confiner.Confine(policy, sandbox.Request{Executable: resolved, Args: cfg.Arguments, ExtraEnv: childEnv})
	if err != nil {
		log.WarnContext(ctx, "mcp client stdio server refused by sandbox", "module", "mcp.client", "server", cfg.Name,
			"generation", generation, "config_revision", revision, "cause", err.Error(), "effect", "MCP server not started")
		return nil, "", nil, nil, fmt.Errorf("sandbox_refused: %w", err)
	}
	command := procspawn.Command(confined.Executable, confined.Args...)
	command.Stderr, command.Dir, command.Env = &stderrTail{}, cfg.WorkingDirectory, confined.Env
	hideConsole(command)
	closeToken, err := confineCommand(command, confined.Confinement)
	if err != nil {
		confined.Release()
		return nil, "", nil, nil, fmt.Errorf("sandbox_refused: %w", err)
	}
	release := func() { closeToken(); confined.Release() }
	return &observedTransport{inner: &commandTransport{command: command}, observer: observer}, resolved, command, release, nil
}

// runtimeCLIEnv is the container runtime CLI's environment: the host's minus
// provider credentials, plus the server's configured variables, which the CLI
// hands into the container by name.
func runtimeCLIEnv(explicit []string) []string {
	var out []string
	for _, entry := range os.Environ() {
		if at := strings.IndexByte(entry, '='); at > 0 && !credentialEnvironmentName(entry[:at]) {
			out = append(out, entry)
		}
	}
	return append(out, explicit...)
}
