package main

import (
	"context"
	"errors"
	"time"
)

// waitForWindowExit observes the actual shell lifetime. A disabled diagnostic
// timer contributes a nil channel; it does not disable native close handling.
func waitForWindowExit(ctx context.Context, shellDone <-chan struct{}, exitAfterSeconds int,
	rendererLost <-chan struct{}, platformQuit ...<-chan struct{}) string {
	var deadline <-chan time.Time
	var quitRequested <-chan struct{}
	if len(platformQuit) != 0 {
		quitRequested = platformQuit[0]
	}
	if exitAfterSeconds >= 0 {
		timer := time.NewTimer(time.Duration(exitAfterSeconds) * time.Second)
		defer timer.Stop()
		deadline = timer.C
	}
	select {
	case <-shellDone:
		return "shell-closed"
	case <-quitRequested:
		return "native-quit-requested"
	case <-rendererLost:
		return "shell-renderer-unrecoverable"
	case <-ctx.Done():
		if exitDeadlineExpired(ctx, exitAfterSeconds) {
			return "exit-after-seconds"
		}
		var retired shellRetired
		if errors.As(context.Cause(ctx), &retired) {
			return string(retired)
		}
		return "interrupt"
	case <-deadline:
		return "exit-after-seconds"
	}
}
