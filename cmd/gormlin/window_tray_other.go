//go:build !windows && !darwin

package main

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/shell"
	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// Only Windows (notification area) and macOS (menu bar) have a status icon.
func attachTrayStatus(context.Context, *shell.Shell, seam.GlobalWorkReader, *statewatch.Hub) {}
