//go:build !windows

package main

import (
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/shell"
)

// The notification-area icon is Windows-only in this build.
func attachTrayStatus(*shell.Shell, seam.GlobalWorkReader) {}
