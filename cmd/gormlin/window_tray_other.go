//go:build !windows && !darwin

package main

import (
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/shell"
)

// Only Windows (notification area) and macOS (menu bar) have a status icon.
func attachTrayStatus(*shell.Shell, seam.GlobalWorkReader) {}
