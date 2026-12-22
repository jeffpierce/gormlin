//go:build !windows

package main

import (
	"log/slog"

	toolsexec "github.com/jeffpierce/gormlin/internal/tools/exec"
)

// projectGuardedKeys is empty here: only Windows keeps variables in a registry.
func projectGuardedKeys() []string { return nil }

// projectPwsh is nil here: only Windows runs Project commands in PowerShell.
func projectPwsh(*slog.Logger) toolsexec.ProjectPwsh { return nil }
