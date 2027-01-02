package container

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Request describes one container launch.
type Request struct {
	Sandbox seam.AgentSandbox
	// Egress is the agent's mode; empty means seam.EgressDefault.
	Egress seam.EgressMode
	// Workspace is the host folder mounted at /workspace.
	Workspace string
	// Workdir is a host path inside Workspace; empty means Workspace.
	Workdir string
	// Argv is the command inside the container, argv[0] first.
	Argv []string
	// Interactive keeps stdin open (-i) for MCP stdio servers.
	Interactive bool
	// HostEnv is the environment of the runtime CLI process itself. Nothing
	// from it enters the container.
	HostEnv []string
	// PassEnv names HostEnv variables to hand into the container (-e NAME,
	// value read from the runtime CLI's environment, never from argv).
	PassEnv []string
}

// Launch is a ready host process that starts the container, plus the means to
// stop it.
type Launch struct {
	Spec seam.JobProcessSpec
	Name string
	// Kill force-stops the container; killing the runtime CLI alone does not.
	Kill func(context.Context) error
	// Release forgets the launch when it will not go through Launcher.
	Release func()
}

// Network maps an agent's egress mode to a container network. A container
// cannot enforce a destination filter, so deny_private and allowlist are
// refused (never mapped to no network); Admin shows the same conflict.
func Network(mode seam.EgressMode) (string, error) {
	if mode == "" || mode == seam.EgressDefault {
		return "bridge", nil
	}
	return "", fmt.Errorf("a container cannot enforce %s", mode)
}

// Wrap checks the runtime and image and builds the `<runtime> run` launch.
func (m *Manager) Wrap(ctx context.Context, req Request) (Launch, error) {
	if req.Sandbox.Mode != seam.SandboxContainer {
		return Launch{}, fmt.Errorf("container sandbox: agent %q is mode %q", req.Sandbox.Agent, req.Sandbox.Mode)
	}
	if req.Sandbox.Image == "" {
		return Launch{}, fmt.Errorf("container sandbox: agent %q has no image configured", req.Sandbox.Agent)
	}
	network, err := Network(req.Egress)
	if err != nil {
		m.log.WarnContext(ctx, "sandbox.container.refused", "module", "sandbox.container", "receipt", true,
			"agent", req.Sandbox.Agent, "egress", req.Egress, "cause", err.Error(), "effect", "command not run")
		return Launch{}, fmt.Errorf("container sandbox: agent %q is refused: %w; change its egress row or its sandbox row in Admin", req.Sandbox.Agent, err)
	}
	if len(req.Argv) == 0 {
		return Launch{}, errors.New("container sandbox: empty command")
	}
	workdir, err := containerWorkdir(req.Workspace, req.Workdir)
	if err != nil {
		return Launch{}, err
	}
	// Probe fresh for every launch: a runtime installed, removed, or with its
	// engine stopped since boot must decide this launch, not the cached view.
	det := m.Refresh(ctx)
	if !det.Available {
		return Launch{}, fmt.Errorf("container sandbox: no container runtime (%s); the command was not run", det.Cause)
	}
	if _, err := runTool(ctx, det.Path, "image", "inspect", req.Sandbox.Image); err != nil {
		return Launch{}, fmt.Errorf("container sandbox: image %q could not be inspected (%w); if it is not present locally, pull it first", req.Sandbox.Image, err)
	}
	name, err := containerName()
	if err != nil {
		return Launch{}, err
	}
	// --pull=never keeps a local-only image local: run must not reach a
	// registry when the image vanishes between inspect and run.
	args := []string{"run", "--pull=never", "--rm", "--name", name, "--network", network,
		"-v", req.Workspace + ":/workspace", "-w", workdir}
	if req.Interactive {
		args = append(args, "-i")
	}
	if uid, gid := os.Getuid(), os.Getgid(); uid >= 0 && gid >= 0 {
		args = append(args, "--user", fmt.Sprintf("%d:%d", uid, gid))
	}
	for _, name := range req.PassEnv {
		args = append(args, "-e", name)
	}
	args = append(args, req.Sandbox.Image)
	args = append(args, req.Argv...)
	m.log.InfoContext(ctx, "sandbox.container.launch", "module", "sandbox.container",
		"runtime", det.Runtime, "container", name, "image", req.Sandbox.Image,
		"network", network, "workdir", workdir, "agent", req.Sandbox.Agent, "receipt", true)
	path := det.Path
	kill := func(ctx context.Context) error {
		_, err := runTool(ctx, path, "kill", name)
		if err != nil && strings.Contains(strings.ToLower(err.Error()), "no such container") {
			return nil // already exited and removed by --rm
		}
		return err
	}
	m.pending.Store(name, kill)
	return Launch{
		Spec: seam.JobProcessSpec{Executable: path, Args: args, Env: req.HostEnv},
		Name: name,
		Kill: kill, Release: func() { m.pending.Delete(name) },
	}, nil
}

func containerWorkdir(workspace, workdir string) (string, error) {
	if workspace == "" {
		return "", errors.New("container sandbox: no workspace root to mount")
	}
	if workdir == "" {
		return "/workspace", nil
	}
	rel, err := filepath.Rel(workspace, workdir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("container sandbox: workdir %q is outside the workspace %q", workdir, workspace)
	}
	if rel == "." {
		return "/workspace", nil
	}
	return "/workspace/" + filepath.ToSlash(rel), nil
}

func containerName() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("container sandbox: container name: %w", err)
	}
	return "gormlin-" + hex.EncodeToString(b[:]), nil
}
