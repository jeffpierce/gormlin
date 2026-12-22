//go:build windows

package main

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/portablepwsh"
	"github.com/jeffpierce/gormlin/internal/sandbox"
	toolsexec "github.com/jeffpierce/gormlin/internal/tools/exec"
)

// projectGuardedKeys are the registry keys Project commands must not read.
func projectGuardedKeys() []string { return sandbox.UserEnvironmentKeys }

// protectNativeProject holds a native provider's own Project commands to the
// two rules its file permissions cannot carry on Windows.
func protectNativeProject(confiner *sandbox.Confiner) error {
	if err := toolsexec.CheckMachineSecrets(); err != nil {
		return err
	}
	return confiner.CloseUserKeys()
}

// projectPwsh is the PowerShell Project commands run in. It sits beside the
// sandbox tool cache in the OS cache folder: Project commands cannot read the
// data root. Nothing is downloaded until the first Project command needs it.
func projectPwsh(log *slog.Logger) toolsexec.ProjectPwsh {
	root := ""
	if base, err := os.UserCacheDir(); err != nil {
		log.Warn("project PowerShell folder unavailable", "module", "tools.exec", "cause", err.Error(), "effect", "Project commands in PowerShell are refused")
	} else {
		root = filepath.Join(base, "gormlin-runtimes", "pwsh")
	}
	manager := portablepwsh.New(root, log)
	return func(ctx context.Context, progress func(string)) (toolsexec.ProjectShell, error) {
		ready, err := manager.Ensure(ctx, progress)
		if err != nil {
			return toolsexec.ProjectShell{}, err
		}
		return toolsexec.ProjectShell{Pwsh: ready.Pwsh, HookEnv: ready.HookEnv()}, nil
	}
}
