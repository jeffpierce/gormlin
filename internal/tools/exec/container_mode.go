package exec

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/sandbox/container"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// ContainerMode is the exec side of the sandbox mode switch. Select reads the
// live configuration for the calling agent; Manager builds the container
// launch. A nil *ContainerMode means every agent runs on the host.
type ContainerMode struct {
	Manager *container.Manager
	Select  func(ctx context.Context, agentID string) (seam.AgentSandbox, seam.EgressMode)
}

// prepareContainer returns the container-run Prepared when the calling agent's
// sandbox is SandboxContainer. ok is false when the agent runs on the host. A
// container agent whose runtime or image is missing gets an error, never a
// host run.
func (t *Tool) prepareContainer(ctx context.Context, p Params, workspaceRoot, cwd string, hostEnv []string) (Prepared, bool, error) {
	if t.containers == nil {
		return Prepared{}, false, nil
	}
	execution := tools.ExecutionContextFrom(ctx)
	agent := string(execution.StandingAgentID)
	sandbox, egress := t.containers.Select(ctx, agent)
	if sandbox.Mode != seam.SandboxContainer {
		// The OS sandbox (job object, bwrap, SBPL) confines files, not
		// destinations, so a destination rule would be silently ignored.
		if egress != "" && egress != seam.EgressDefault {
			return Prepared{}, true, fmt.Errorf("exec: agent %q has egress mode %s, which the %s sandbox cannot enforce on commands; the command was not run; set the agent's egress row to default or its sandbox row to container in Admin", agent, egress, sandbox.Mode)
		}
		return Prepared{}, false, nil
	}
	if execution.PermissionTier.Tier == seam.PermissionTierProject {
		return Prepared{}, true, projectRefusal(ctx, "container_boundary_unavailable", "This agent's commands are set to run in a container, and Gormlin cannot hold a container to the limits of Project mode, so the command was not run; remove the agent's container row in Admin > Tools & Sandbox > Agent sandboxes, or use Full access, where the container is used", nil)
	}
	// The host runtime table does not apply inside the image: a bare command
	// runs through the image's sh, and explicit Args run directly.
	argv := append([]string{p.Command}, p.Args...)
	if len(p.Args) == 0 {
		argv = []string{"sh", "-c", p.Command}
	}
	launch, err := t.containers.Manager.Wrap(ctx, container.Request{
		Sandbox: sandbox, Egress: egress, Workspace: workspaceRoot, Workdir: cwd,
		Argv: argv, HostEnv: hostEnv,
	})
	if err != nil {
		return Prepared{}, true, fmt.Errorf("exec: %w", err)
	}
	// Job records keep the command run inside the image, not the runtime CLI.
	return Prepared{Spec: launch.Spec, Runtime: "container:" + sandbox.Image, CWD: cwd, Container: &launch,
		Executable: argv[0], Argv: argv[1:]}, true, nil
}
