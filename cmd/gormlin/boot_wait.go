package main

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

func withRunDeadline(ctx context.Context, seconds int) (context.Context, context.CancelFunc) {
	if seconds < 0 {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, time.Duration(seconds)*time.Second)
}

func exitDeadlineExpired(ctx context.Context, seconds int) bool {
	return seconds >= 0 && errors.Is(ctx.Err(), context.DeadlineExceeded)
}

// waitForExit blocks until the diagnostics deadline or an interrupt. A
// negative exitAfterSeconds means no deadline was requested.
func waitForExit(ctx context.Context, log *slog.Logger, exitAfterSeconds int) string {
	if exitAfterSeconds >= 0 {
		log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "run",
			"exit_after_seconds", exitAfterSeconds)
		select {
		case <-time.After(time.Duration(exitAfterSeconds) * time.Second):
			return "exit-after-seconds"
		case <-ctx.Done():
			if exitDeadlineExpired(ctx, exitAfterSeconds) {
				return "exit-after-seconds"
			}
			return "interrupt"
		}
	}
	log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "run", "until", "interrupt")
	<-ctx.Done()
	return "interrupt"
}
