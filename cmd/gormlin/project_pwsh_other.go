//go:build !windows

package main

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/sandbox"
	toolsexec "github.com/jeffpierce/gormlin/internal/tools/exec"
)

// projectGuardedKeys is empty here: only Windows keeps variables in a registry.
func projectGuardedKeys() []string { return nil }

func protectNativeProject(*sandbox.Confiner) error { return nil }

// projectPwsh is nil here: only Windows runs Project commands in PowerShell.
func projectPwsh(*slog.Logger) toolsexec.ProjectPwsh { return nil }
