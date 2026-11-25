package goalruntime

import (
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// activeTimeCounts is what an elapsed-time budget counts, in the words the
// operator and the agent see.
const activeTimeCounts = "seconds the goal was active while Gormlin ran; paused, blocked or stopped time, sleep and time Gormlin was not running are not counted"

// noteGoalState tells the active-time clock a goal's state as a read or a
// command saw it. It is in memory only and never waits on a file.
func (r *Runtime) noteGoalState(id seam.OpaqueID, state seam.GoalState, by string) {
	r.activeClock().observe(id, state, false, by)
}

// boundaryActiveTime adds the goal's open span to its total at a turn
// boundary and logs the total beside the wall-clock age of the goal.
func (r *Runtime) boundaryActiveTime(view seam.GoalView) activeReading {
	c := r.activeClock()
	if c == nil {
		return activeReading{}
	}
	c.observe(view.GoalID, view.State, true, "turn_boundary")
	reading := c.reading(view.GoalID)
	wall := time.Since(view.CreatedAt)
	slept, step := processSlept(), processClockStep()
	because := []string{"time the goal was paused, blocked, out of budget or stopped, and time Gormlin was not running, are not counted"}
	if slept >= time.Second {
		because = append(because, fmt.Sprintf("the machine slept %s while this Gormlin ran", slept.Round(time.Second)))
	}
	if step >= time.Second || step <= -time.Second {
		because = append(because, fmt.Sprintf("the wall clock was moved %s while this Gormlin ran", step.Round(time.Second)))
	}
	attrs := []any{"module", "goals", "goal_id", view.GoalID, "goal_revision", view.Revision, "state", view.State,
		"active_s", reading.ActiveMS / 1000, "wall_s", int64(wall.Seconds()), "process_slept_s", int64(slept.Seconds()),
		"process_clock_step_s", int64(step.Seconds()), "sleep_free_clock", sleepFreeOK, "saved_total_found", reading.Saved,
		"saved_by_earlier_start", reading.Saved && reading.SavedBoot != c.store.BootEpoch(), "differs_because", strings.Join(because, "; ")}
	if reading.Err != nil {
		slog.Default().Warn("goal active time observed", append(attrs, "cause", reading.Err.Error())...)
	} else {
		slog.Default().Info("goal active time observed", attrs...)
	}
	return reading
}

// elapsedBudget measures an elapsed-time budget against the goal's active time.
func elapsedBudget(selected seam.GoalBudget, reading activeReading, at time.Time) seam.GoalBudgetObservation {
	if reading.Err != nil {
		return usageUnreadable(selected, at, "The goal's saved active time could not be read: "+reading.Err.Error())
	}
	if !reading.Known {
		return seam.GoalBudgetObservation{BudgetID: selected.BudgetID, Unit: selected.Unit, State: "unavailable", Coverage: "unavailable", ObservedAt: at,
			Counts: activeTimeCounts, Reason: "active time is counted from when the goal is next active"}
	}
	seconds := strconv.FormatInt(reading.ActiveMS/1000, 10)
	return seam.GoalBudgetObservation{BudgetID: selected.BudgetID, Unit: selected.Unit, State: "within_limit", Coverage: "complete",
		ObservedValue: &seconds, ObservedAt: at, Counts: activeTimeCounts}
}

// activeSeconds is the goal's active time for the goal view, nil when it is
// not known (a goal from before active time was counted, or an unreadable record).
func (r *Runtime) activeSeconds(view seam.GoalView) *string {
	c := r.activeClock()
	if c == nil {
		return nil
	}
	c.observe(view.GoalID, view.State, false, "goal_read")
	reading := c.reading(view.GoalID)
	if reading.Err != nil || !reading.Known {
		return nil
	}
	seconds := strconv.FormatInt(reading.ActiveMS/1000, 10)
	return &seconds
}
