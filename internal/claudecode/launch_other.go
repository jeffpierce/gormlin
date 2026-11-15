//go:build !windows && !darwin && !linux

package claudecode

// Linux still has no documented terminal launcher selected by the product. macOS
// uses launch_darwin.go; this fallback never substitutes a hidden process.

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// LaunchTerminal refuses on this platform. It never launches a hidden process as a
// substitute for a visible window.
func LaunchTerminal(context.Context, string, []string) error {
	return refuse("signin-launch", seam.RefusalDependencyUnavailable, DetailLauncherAbsent, nil)
}
