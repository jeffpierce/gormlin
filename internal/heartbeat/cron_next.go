package heartbeat

import (
	"fmt"
	"time"
)

// cronSearchDays bounds the next-fire search to 4 years (1461 days), enough
// for a Feb 29 expression and nothing longer.
const cronSearchDays = 1461

// Next returns the first fire time strictly after `after`, evaluated in
// `after`'s location (the machine's local zone for every caller here).
//
// DST: a wall-clock time that does not exist (spring forward gap) is skipped
// for that day, not shifted. A wall-clock time that occurs twice (fall back)
// fires once, at its first occurrence. An expression that never matches within
// 4 years (for example 0 0 31 2 *) returns an error.
func (c *Cron) Next(after time.Time) (time.Time, error) {
	loc := after.Location()
	y, m, d := after.Date()
	for i := 0; i < cronSearchDays; i++ {
		day := time.Date(y, m, d+i, 0, 0, 0, 0, loc)
		if !c.dayMatches(day) {
			continue
		}
		for h := 0; h < 24; h++ {
			if c.hour&(1<<uint(h)) == 0 {
				continue
			}
			for mi := 0; mi < 60; mi++ {
				if c.minute&(1<<uint(mi)) == 0 {
					continue
				}
				t := time.Date(day.Year(), day.Month(), day.Day(), h, mi, 0, 0, loc)
				if t.Hour() != h || t.Minute() != mi {
					continue // inside a DST gap
				}
				if t.After(after) {
					return t, nil
				}
			}
		}
	}
	return time.Time{}, fmt.Errorf("heartbeat: cron %q never fires within 4 years", c.expr)
}

// dayMatches applies the usual rule: when both day fields are restricted
// either may match; otherwise both must (the starred one matches every day).
func (c *Cron) dayMatches(day time.Time) bool {
	if c.month&(1<<uint(day.Month())) == 0 {
		return false
	}
	domOK := c.dom&(1<<uint(day.Day())) != 0
	dowOK := c.dow&(1<<uint(day.Weekday())) != 0
	if !c.domStar && !c.dowStar {
		return domOK || dowOK
	}
	return domOK && dowOK
}
