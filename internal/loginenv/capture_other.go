//go:build !darwin

package loginenv

import (
	"context"
	"log/slog"
)

func Start(_ context.Context, logger *slog.Logger, _ []string, _ func(Status)) *Capture {
	if logger == nil {
		logger = slog.Default()
	}
	logger.Info("login shell environment skipped", "module", "cli", "reason", "platform")
	return completedCapture(Status{State: "skipped", Cause: "platform", ExitCode: -1}, logger)
}
