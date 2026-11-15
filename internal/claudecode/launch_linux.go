//go:build linux

package claudecode

import (
	"context"
	"errors"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/signinterminal"
)

// LaunchTerminal opens the host-resolved command in a supported visible terminal.
func LaunchTerminal(ctx context.Context, executable string, args []string) error {
	script, err := signInScript(executable, args)
	if err != nil {
		return refuse("signin-launch", seam.RefusalPolicyHold, DetailPathNotLaunchable, err)
	}
	if err := signinterminal.Launch(ctx, string(script)); err != nil {
		detail, cause := DetailTerminalOpenFailed, seam.RefusalDependencyUnavailable
		if errors.Is(err, signinterminal.ErrUnavailable) {
			detail = DetailLauncherAbsent
		}
		if errors.Is(err, context.Canceled) {
			cause = seam.RefusalCancelled
		}
		if errors.Is(err, context.DeadlineExceeded) {
			cause = seam.RefusalDeadlineExceeded
		}
		return refuse("signin-launch", cause, detail, err)
	}
	return nil
}
