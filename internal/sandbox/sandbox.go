// Package sandbox confines the child processes agents start: commands run by
// exec and background jobs, and MCP stdio servers. It rewrites one launch
// (executable, argv, environment) into a confined launch: a wrapper tool on
// Linux and macOS, a declared token on Windows. The OS tier writes only the
// workspace, a per-process temp folder and the tool cache at lower tiers,
// hiding the data root, browser profile and OS credential stores. Full host
// launches bypass these protections and inherit the complete host environment.
package sandbox

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/procspawn"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Confiner turns agent child launches into confined launches. Security is read
// on every launch so an Admin edit applies to the next child.
type Confiner struct {
	Security func() seam.SecurityConfig
	// ReadProjectBoundary resolves host permissions and protected locations for exec.
	ReadProjectBoundary func(context.Context, string, seam.OpaqueID) (*seam.ProjectReadBoundary, error)
	// DataRoot is hidden from confined children, not Full host launches.
	DataRoot string
	// DenyRead lists further roots hidden from confined children (browser profile).
	DenyRead []string
	// CacheRoot is the tool cache write-limited children use (go-build, Go
	// modules, npm, pip). It must lie outside DataRoot.
	CacheRoot string
	// GuardedKeys are the HKEY_CURRENT_USER keys closed to Project commands on
	// Windows (UserEnvironmentKeys). Gormlin changes their permissions, so
	// tests name scratch keys; with none set Project commands are refused.
	GuardedKeys []string
	Log         *slog.Logger
}

// Policy is the confinement for one child process.
type Policy struct {
	AgentID   string
	Mode      seam.SandboxMode
	Image     string
	Full      bool
	Workspace string
	Project   *seam.ProjectReadBoundary
	// OperationID and ToolCallID name the call in the Project launch receipt.
	OperationID seam.OpaqueID
	ToolCallID  string
}

// Request is one launch to confine. ExtraEnv entries (NAME=value) are added to
// the selected environment (minimal when confined, inherited at Full); MCP
// servers pass their configured variables here.
type Request struct {
	Executable string
	Args       []string
	ExtraEnv   []string
	// ReadOnly are folders of host-chosen programs a Project command may read,
	// such as the PowerShell it runs in. The model never supplies them.
	ReadOnly []string
}

// Confined is the launch to run instead of the Request. Confinement is set on
// Windows, where the launcher builds the child's token from it. Release
// removes the per-process temp folder and is safe to call more than once.
type Confined struct {
	Executable  string
	Args        []string
	Env         []string
	Temp        string
	Confinement seam.ChildConfinement
	Release     func()
	OnStarted   func(context.Context, int, seam.JobTarget)
	// Environment and OnLaunchThread are JobProcessSpec's fields of that use.
	Environment    uintptr
	OnLaunchThread func(func())
}

// ErrNoMechanism means this platform has no working confinement; the child is
// refused rather than run unconfined.
var ErrNoMechanism = errors.New("no sandbox mechanism on this platform")

// Sandbox resolves agent's sandbox choice: its own entry, else the "*" entry,
// else SandboxOS.
func (c *Confiner) Sandbox(agent string) seam.AgentSandbox {
	out := seam.AgentSandbox{Agent: agent, Mode: seam.SandboxOS}
	var wildcard *seam.AgentSandbox
	for _, s := range c.Security().Sandboxes {
		s := s
		switch {
		case agent != "" && s.Agent == agent:
			return s
		case s.Agent == "*":
			wildcard = &s
		}
	}
	if wildcard != nil {
		out.Mode, out.Image = wildcard.Mode, wildcard.Image
	}
	return out
}

// PolicyFor is agent's confinement; full is the full permission tier.
func (c *Confiner) PolicyFor(agent string, full bool, workspace string) Policy {
	s := c.Sandbox(agent)
	return Policy{AgentID: agent, Mode: s.Mode, Image: s.Image, Full: full, Workspace: workspace}
}

// Confine builds the confined launch and logs its receipt. It fails with the
// cause, logged once here, when the mode is unusable or the platform cannot
// confine.
func (c *Confiner) Confine(p Policy, r Request) (Confined, error) {
	log := c.Log
	if log == nil {
		log = slog.Default()
	}
	confined, launch, w, err := c.confine(p, r)
	if p.Project != nil {
		if err == nil {
			confined.OnStarted = launch.projectStartReceipt(log, p, w, r.Executable)
		}
		return confined, err
	}
	if err != nil {
		log.Warn("sandbox child refused", "module", "sandbox", "receipt", true, "agent", p.AgentID,
			"tier", tierName(p.Full), "mode", string(p.Mode), "executable", filepath.Base(r.Executable), "cause", err.Error(), "effect", "child not started")
		return Confined{}, err
	}
	log.Info("sandbox child started", "module", "sandbox", "receipt", true,
		"agent", p.AgentID, "tier", tierName(p.Full), "mode", string(p.Mode), "mechanism", w.mechanism,
		"write_roots", launch.writeRoots(), "denied_roots", len(launch.masked), "protections_set", w.changes,
		"executable", filepath.Base(r.Executable))
	return confined, nil
}

func (c *Confiner) confine(p Policy, r Request) (Confined, launchSpec, wrapped, error) {
	if p.Mode == "" {
		p.Mode = seam.SandboxOS
	}
	switch p.Mode {
	case seam.SandboxOS:
	case seam.SandboxContainer:
		return Confined{}, launchSpec{}, wrapped{}, fmt.Errorf("sandbox: agent %q is set to container mode and no container launcher is installed", p.AgentID)
	default:
		return Confined{}, launchSpec{}, wrapped{}, fmt.Errorf("sandbox: agent %q has unknown sandbox mode %q", p.AgentID, p.Mode)
	}
	if p.Full && p.Project != nil {
		return Confined{}, launchSpec{}, wrapped{}, errors.New("sandbox: a Project boundary requires confined access")
	}
	// Full access is unconfined (project lead, 2026-11-10: nothing is blocked under full
	// access). The child runs as the operator would run it: no OS sandbox, no
	// hidden data root or credential store, the whole environment. Cost: the
	// child can read and change anything the operator can. The lower tiers and
	// an operator-chosen container keep their confinement.
	if p.Full {
		return Confined{Executable: r.Executable, Args: r.Args, Env: append(os.Environ(), r.ExtraEnv...), Release: func() {}},
			launchSpec{full: true, workspace: p.Workspace}, wrapped{mechanism: "none"}, nil
	}
	if !filepath.IsAbs(p.Workspace) {
		return Confined{}, launchSpec{}, wrapped{}, fmt.Errorf("sandbox: workspace %q is not an absolute path", p.Workspace)
	}
	workspace, err := filepath.EvalSymlinks(p.Workspace)
	if err != nil {
		return Confined{}, launchSpec{}, wrapped{}, fmt.Errorf("sandbox: workspace: %w", err)
	}
	launch := launchSpec{workspace: workspace}
	if p.Project == nil {
		launch.masked = c.maskedRoots()
	}
	if !p.Full {
		if launch.cache, err = c.cacheFolder(); err != nil {
			return Confined{}, launchSpec{}, wrapped{}, err
		}
		if p.Project != nil && !sameSpelling(launch.cache, c.CacheRoot) {
			return Confined{}, launchSpec{}, wrapped{}, errors.New("sandbox: Project tool cache must not resolve outside its configured path")
		}
	}
	scratch, err := procspawn.WorkerTempRoot()
	if err != nil {
		return Confined{}, launchSpec{}, wrapped{}, err
	}
	temp, err := os.MkdirTemp(scratch, "gormlin-sbx-")
	if err != nil {
		return Confined{}, launchSpec{}, wrapped{}, fmt.Errorf("sandbox: create temp folder: %w", err)
	}
	release := func() { _ = os.RemoveAll(temp) }
	if launch.temp, err = filepath.EvalSymlinks(temp); err != nil {
		release()
		return Confined{}, launchSpec{}, wrapped{}, fmt.Errorf("sandbox: temp folder: %w", err)
	}
	if p.Project != nil {
		launch.project, err = c.projectLaunch(launch, p.Project, r.ReadOnly)
	} else {
		err = launch.outsideMasked()
	}
	if err != nil {
		release()
		return Confined{}, launchSpec{}, wrapped{}, err
	}
	extra := cacheEnv(launch.cache)
	if p.Project != nil {
		project, err := projectEnv(launch.temp)
		if err != nil {
			release()
			return Confined{}, launchSpec{}, wrapped{}, fmt.Errorf("sandbox: prepare the command's own settings folder: %w", err)
		}
		extra = append(extra, project...)
	}
	w, err := c.wrap(launch, r.Executable, r.Args)
	if err != nil {
		release()
		return Confined{}, launchSpec{}, wrapped{}, fmt.Errorf("sandbox: %w", err)
	}
	if w.release != nil {
		release = func() { w.release(); _ = os.RemoveAll(temp) }
	}
	env := MinimalEnv(os.Environ(), workspace, launch.temp, append(extra, r.ExtraEnv...))
	return Confined{Executable: w.exe, Args: w.args, Env: env, Temp: launch.temp, Confinement: w.confinement, Release: release,
		Environment: w.environment, OnLaunchThread: w.launchThread}, launch, w, nil
}

// cacheFolder creates the tool cache on first use.
func (c *Confiner) cacheFolder() (string, error) {
	if c.CacheRoot == "" || !filepath.IsAbs(c.CacheRoot) {
		return "", fmt.Errorf("sandbox: no absolute tool cache folder is configured (%q)", c.CacheRoot)
	}
	if err := os.MkdirAll(c.CacheRoot, 0o700); err != nil {
		return "", fmt.Errorf("sandbox: create tool cache folder: %w", err)
	}
	real, err := filepath.EvalSymlinks(c.CacheRoot)
	if err != nil {
		return "", fmt.Errorf("sandbox: tool cache folder: %w", err)
	}
	return real, nil
}

// wrapped is one platform's confined launch. changes lists the lasting folder
// protections this launch had to put in place first (Windows).
type wrapped struct {
	exe         string
	args        []string
	mechanism   string
	confinement seam.ChildConfinement
	changes     []string
	// environment is the Windows process security environment, release what
	// to undo after the child has ended, launchThread the Linux thread to
	// start it from.
	environment  uintptr
	release      func()
	launchThread func(func())
	// socketGuard names what keeps a Linux Project child off host sockets.
	socketGuard string
}

type launchSpec struct {
	full      bool
	workspace string
	temp      string
	cache     string
	masked    []string
	project   *projectLaunch
}

func (l launchSpec) writeRoots() []string {
	if l.full {
		return []string{"*"}
	}
	return []string{l.workspace, l.temp, l.cache}
}

// outsideMasked refuses a writable root inside a protected path: the child
// would then read what it must not.
func (l launchSpec) outsideMasked() error {
	for _, root := range []string{l.workspace, l.temp, l.cache} {
		for _, m := range l.masked {
			if root != "" && within(m, root) {
				return fmt.Errorf("sandbox: %q is inside the protected path %q", root, m)
			}
		}
	}
	return nil
}

func tierName(full bool) string {
	if full {
		return "full"
	}
	return "write_limited"
}

// within reports whether child is parent or lies under it.
func within(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
