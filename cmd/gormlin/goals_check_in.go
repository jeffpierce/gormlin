package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// goalCheckInGap is the least time between two check-in passes that goal
// writes started: a goal's turn writes its file often, and the check-in rule
// is measured in minutes. The due moment's own timer is never held back.
var goalCheckInGap = 30 * time.Second

// goalCheckInRetry is the first wait before a failed check-in is tried again.
const goalCheckInRetry = time.Minute

// startGoalCheckIns keeps active goals worked on: a goal waiting on work that
// has not reported gets a check-in turn once its agent has been idle for
// seam.GoalCheckInInterval, until it is complete, paused, stopped, blocked or
// out of budget. It looks once when the normal host is published, then at the
// moment the earliest parked goal becomes due, and again whenever a goal file
// is written (its decisions, requests or state moved, so that moment may too).
func (w *windowStartup) startGoalCheckIns() {
	w.workers.Add(1)
	go func() {
		defer w.workers.Done()
		select {
		case <-w.ctx.Done():
			return
		case <-w.publishedCh:
		}
		w.mu.RLock()
		normal, published := w.normal, w.published
		w.mu.RUnlock()
		if !published || normal == nil || normal.checkInGoals == nil || normal.goalCheckInDue == nil || normal.goalChanges == nil {
			return
		}
		defer normal.goalChanges.Close()
		runGoalCheckIns(w.ctx, w.log, normal.goalChanges.C(), normal.checkInGoals, normal.goalCheckInDue)
	}()
}

// runGoalCheckIns is the check-in loop: one evaluation at start, then one at
// the earliest due moment or when changes is raised. A failed check-in, or a
// goal still due after a pass, is tried again on a backoff from a minute.
func runGoalCheckIns(ctx context.Context, log *slog.Logger, changes <-chan struct{}, checkIn func(context.Context) error,
	due func(context.Context) (time.Time, bool, error)) {
	log.Info("goal check-in started", "module", "goals", "receipt", true,
		"wakes_on", "the earliest moment a parked goal is due; a goal write; a failed check-in's retry")
	lastCause := ""
	retry := statewatch.Backoff{First: goalCheckInRetry, Max: 10 * time.Minute}
	statewatch.Loop{Wake: changes, Gap: goalCheckInGap, Pass: func(now time.Time) time.Time {
		err := checkIn(ctx)
		if ctx.Err() != nil {
			return time.Time{}
		}
		lastCause = noteGoalCheckIn(log, err, lastCause)
		next, parked, dueErr := due(ctx)
		if dueErr != nil {
			lastCause = noteGoalCheckIn(log, dueErr, lastCause)
		}
		if err != nil || dueErr != nil || (parked && !next.After(time.Now())) {
			return time.Now().Add(retry.Next())
		}
		retry.Reset()
		if !parked {
			log.Debug("goal check-in idle", "module", "goals", "decision", "no_goal_parked")
			return time.Time{}
		}
		log.Debug("goal check-in armed", "module", "goals", "next_due_at", next)
		return next
	}}.Run(ctx)
}

// noteGoalCheckIn logs a failure once per cause and its recovery once.
func noteGoalCheckIn(log *slog.Logger, err error, lastCause string) string {
	if err == nil {
		if lastCause != "" {
			log.Info("goal check-in recovered", "module", "goals")
		}
		return ""
	}
	cause, _ := diag.RedactOperatorSummary(err.Error())
	if chars := []rune(cause); len(chars) > 512 {
		cause = string(chars[:512])
	}
	if cause != lastCause {
		log.Warn("goal check-in failed", "module", "goals", "cause", cause,
			"effect", "a waiting goal was not checked in on; it is tried again from a minute later")
	}
	return cause
}
