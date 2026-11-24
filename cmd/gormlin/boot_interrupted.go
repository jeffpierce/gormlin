package main

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/homes"
)

// settleInterruptedJobs settles prior command work only for the window recovery owner.
// Write-capable headless launches now claim the profile too, but deliberately
// retain their sweep-free behavior. Read-only dumps never reach this stage.
// The jobs sweep uses the saved active set. Goal settlement uses the goal
// authority's writer locks once that authority is available to chat.
func settleInterruptedJobs(l *homes.Homes, owner bool, log *slog.Logger) (string, error) {
	if !owner {
		log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "jobs-interrupted",
			"skipped", true, "reason", "not_window_recovery_owner")
		return "", nil
	}
	interrupted, err := l.Jobs.MarkInterrupted()
	if err != nil {
		return "jobs-interrupted", err
	}
	log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "jobs-interrupted", "count", interrupted)
	return "", nil
}
