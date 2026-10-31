package heartbeat

import (
	"errors"
	"time"
)

const (
	minIntervalSeconds = 30
	maxIntervalSeconds = 365 * 24 * 60 * 60
)

// Timing is exactly one of an interval (a heartbeat) or a cron expression.
// Build one only with NewTiming; the zero value is the "neither" state and
// is refused everywhere it could matter.
type Timing struct {
	interval time.Duration
	cron     *Cron
}

// NewTiming validates the wire pair once: exactly one of intervalSeconds
// (30 to one year) or cron may be set.
func NewTiming(intervalSeconds int64, cron string) (Timing, error) {
	switch {
	case intervalSeconds != 0 && cron != "":
		return Timing{}, errors.New("heartbeat: a schedule has either interval_seconds or cron, not both")
	case intervalSeconds == 0 && cron == "":
		return Timing{}, errors.New("heartbeat: a schedule needs interval_seconds (30 to 31536000) or cron; " + CronShape)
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

func (t Timing) IsCron() bool { return t.cron != nil }

// Wire returns the (interval_seconds, cron) pair; exactly one is set.
func (t Timing) Wire() (int64, string) {
	if t.cron != nil {
		return 0, t.cron.String()
	}
	return int64(t.interval / time.Second), ""
}

// First is the first due time for a schedule created or retimed at now.
func (t Timing) First(now time.Time) (time.Time, error) {
	if t.cron != nil {
		return t.cron.Next(now.In(time.Local))
	}
	return now.Add(t.interval), nil
}

// Advance returns the next due time after `due` has been claimed at now.
// Missed runs coalesce into the one claim being made.
func (t Timing) Advance(due, now time.Time) (time.Time, error) {
	if t.cron != nil {
		return t.cron.Next(now.In(time.Local))
	}
	return dueAdvance(due, now, int64(t.interval/time.Second)), nil
}
