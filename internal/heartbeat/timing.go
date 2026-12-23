package heartbeat

import (
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	minIntervalSeconds = 30
	maxIntervalSeconds = 365 * 24 * 60 * 60
)

// Timing is exactly one of an interval (a heartbeat), a cron expression or a
// trigger (heartbeat_trigger.go). Build one only with NewTiming; the zero
// value is the "none" state and is refused everywhere it could matter.
type Timing struct {
	interval time.Duration
	cron     *Cron
	trigger  *seam.HeartbeatTrigger
}

// NewTiming validates the wire triple once: exactly one of intervalSeconds
// (30 to one year), cron or trigger may be set. A trigger comes back
// normalized (server trimmed, while_busy "" saved as drop); read it with
// Trigger.
func NewTiming(intervalSeconds int64, cron string, trigger *seam.HeartbeatTrigger) (Timing, error) {
	set := 0
	for _, on := range []bool{intervalSeconds != 0, cron != "", trigger != nil} {
		if on {
			set++
		}
	}
	switch {
	case set > 1:
		return Timing{}, errors.New("heartbeat: a schedule has exactly one of interval_seconds, cron or trigger, not more")
	case set == 0:
		return Timing{}, errors.New("heartbeat: a schedule needs interval_seconds (30 to 31536000), cron or trigger; " + CronShape)
	case trigger != nil:
		t, err := normalizeTrigger(*trigger)
		if err != nil {
			return Timing{}, err
		}
		return Timing{trigger: &t}, nil
	case cron != "":
		c, err := ParseCron(cron)
		if err != nil {
			return Timing{}, err
		}
		if _, err = c.Next(time.Now()); err != nil {
			return Timing{}, err
		}
		return Timing{cron: c}, nil
	case intervalSeconds < minIntervalSeconds || intervalSeconds > maxIntervalSeconds:
		return Timing{}, errors.New("heartbeat: interval_seconds must be from 30 to 31536000")
	}
	return Timing{interval: time.Duration(intervalSeconds) * time.Second}, nil
}

func (t Timing) IsCron() bool    { return t.cron != nil }
func (t Timing) IsTrigger() bool { return t.trigger != nil }

// Trigger is a copy of the normalized trigger, nil for clock timings.
func (t Timing) Trigger() *seam.HeartbeatTrigger { return cloneTrigger(t.trigger) }

// First is the first due time for a schedule created or retimed at now. A
// trigger schedule is not due until a notice fires it: the zero time.
func (t Timing) First(now time.Time) (time.Time, error) {
	if t.trigger != nil {
		return time.Time{}, nil
	}
	if t.cron != nil {
		return t.cron.Next(now.In(time.Local))
	}
	return now.Add(t.interval), nil
}

// A pause can win before the scheduler claims a due slot. Never catch it
// up on resume. Even a deferred trigger notice belongs to the old run.
func (s *Store) resumeDue(id seam.OpaqueID, timing Timing, due, now time.Time) (time.Time, error) {
	if due.IsZero() || (!timing.IsTrigger() && due.After(now)) {
		return due, nil
	}
	next, err := timing.Advance(due, now)
	if err != nil {
		return time.Time{}, err
	}
	s.log.Info("heartbeat.resume_skip_due", "schedule_id", id, "cause", "paused_before_claim", "saved_due_at", due, "next_due_at", next.UTC())
	return next.UTC(), nil
}

// Advance returns the next due time after `due` has been claimed at now.
// Missed runs coalesce into the one claim being made. A claimed trigger
// schedule goes back to not due (the zero time).
func (t Timing) Advance(due, now time.Time) (time.Time, error) {
	if t.trigger != nil {
		return time.Time{}, nil
	}
	if t.cron != nil {
		return t.cron.Next(now.In(time.Local))
	}
	return dueAdvance(due, now, int64(t.interval/time.Second)), nil
}
