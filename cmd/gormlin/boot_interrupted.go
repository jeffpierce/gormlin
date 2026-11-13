package main

import (
	"log/slog"

	goalstore "github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes"
)

// settleInterruptedWork marks jobs and goals still running from an earlier
// process as interrupted. Only the profile's window owner does it: a headless
// launch (--no-window, --dump-transcript) takes no instance claim and can run
// beside a live window whose jobs and goals really are running. It returns the
// stage that failed with its error.
func settleInterruptedWork(l *homes.Homes, owner bool, log *slog.Logger) (string, error) {
	if !owner {
		log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "jobs-interrupted",
			"skipped", true, "reason", "headless_launch_does_not_own_profile")
		return "", nil
	}
	interrupted, err := l.Jobs.MarkInterrupted()
	if err != nil {
		return "jobs-interrupted", err
	}
	log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "jobs-interrupted", "count", interrupted)
	// A goal's state lives in its goal body; the goals package settles an
	// active goal from the earlier run as blocked (interrupted) there.
	interruptedGoals, err := goalstore.MarkInterruptedAtBoot(l.Jobs, log)
	if err != nil {
		return "goals-interrupted", err
	}
	log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "goals-interrupted", "count", interruptedGoals)
	return "", nil
}
