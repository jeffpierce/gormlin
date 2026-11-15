//go:build linux

package codexsignin

import (
	"context"
	"errors"
	"github.com/jeffpierce/gormlin/internal/signinterminal"
)

// Launch exports the exact account home inside its own terminal shell.
func Launch(ctx context.Context, plan Plan) error {
	if !launchable(plan.Executable) || !launchable(plan.CodexHome) {
		return refuse(CausePathNotLaunchable, nil)
	}
	if err := signinterminal.Launch(ctx, shellScript(plan)); err != nil {
		cause := CauseTerminalFailed
		if errors.Is(err, signinterminal.ErrUnavailable) {
			cause = CauseLauncherAbsent
		}
		return refuse(cause, err)
	}
	return nil
}
