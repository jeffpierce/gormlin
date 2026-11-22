package main

import (
	"log/slog"

	goalstore "github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes"
)

// settleInterruptedWork settles prior work only for the window recovery owner.
// Write-capable headless launches now claim the profile too, but deliberately
// retain their sweep-free behavior. Read-only dumps never reach this stage.
// previous is how the previous window session ended (reportPreviousSession),
// so it runs after that scan.
func settleInterruptedWork(l *homes.Homes, owner bool, previous goalstore.PreviousExit, log *slog.Logger) (string, error) {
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
	// A goal's state lives in its goal body; the goals package settles an
	// active goal from the earlier run there: kept active after an orderly
	// shutdown, parked through a clean exit, or a first crash; blocked
	// (interrupted) after a second crash.
	interruptedGoals, err := goalstore.MarkInterruptedAtBoot(l.Jobs, previous, log)
	if err != nil {
		return "goals-interrupted", err
	}
	log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "goals-interrupted", "count", interruptedGoals)
	return "", nil
}
