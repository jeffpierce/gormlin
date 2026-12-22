//go:build !windows

package main

import (
	"log/slog"

	toolsexec "github.com/jeffpierce/gormlin/internal/tools/exec"
)

// projectPwsh is nil here: only Windows runs Project commands in PowerShell.
func projectPwsh(*slog.Logger) toolsexec.ProjectPwsh { return nil }
