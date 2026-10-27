package usage

import (
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type calendarWindow struct {
	start, end        time.Time
	date, zone, label string
}

// local is injected only for deterministic calendar checks; production passes
// time.Local so host OS timezone, not browser timezone, determines the day.
func resolveCalendar(q seam.UsageSummaryRequest, now time.Time, local *time.Location) (calendarWindow, error) {
	var w calendarWindow
	calendar := q.CalendarDate != "" || q.CalendarTimezone != ""
	if calendar && (q.WindowStart != nil || q.WindowEnd != nil) {
		return w, errors.New("calendar fields cannot be combined with explicit UTC bounds")
	}
	if (q.WindowStart == nil) != (q.WindowEnd == nil) {
		return w, errors.New("both UTC window bounds required")
	}
	if q.WindowStart != nil {
		w.start = q.WindowStart.UTC()
		w.end = q.WindowEnd.UTC()
		w.label = "UTC"
	} else {
		date, zone := q.CalendarDate, q.CalendarTimezone
		if !calendar {
			date, zone = "today", "UTC"
		}
		if date == "" || zone == "" {
			return w, errors.New("calendar_date and calendar_timezone must be paired")
		}
		loc := time.UTC
		switch zone {
		case "UTC":
		case "local":
			if local == nil {
				return w, errors.New("host local timezone unavailable")
			}
			loc = local
		default:
			return w, errors.New("calendar_timezone must be local or UTC")
		}
		if date == "today" {
			if q.Cursor != "" && calendar {
				return w, errors.New("calendar pagination requires the resolved date, not today")
			}
			date = now.In(loc).Format("2006-01-02")
		}
		parsed, err := time.Parse("2006-01-02", date)
		if err != nil || parsed.Format("2006-01-02") != date || len(date) != 10 {
			return w, errors.New("calendar_date must be today or strict YYYY-MM-DD")
		}
		start := time.Date(parsed.Year(), parsed.Month(), parsed.Day(), 0, 0, 0, 0, loc)
		if start.Format("2006-01-02") != date {
			return w, errors.New("calendar date does not exist in host timezone")
		}
		w.start, w.end = start.UTC(), start.AddDate(0, 0, 1).UTC()
		w.date, w.zone = date, zone
		w.label = "UTC"
		if zone == "local" {
			w.label = fmt.Sprintf("%s (host local, UTC%s)", start.Format("MST"), start.Format("-07:00"))
		}
	}
	if !w.end.After(w.start) || w.end.Sub(w.start) > 31*24*time.Hour {
		return w, errors.New("usage window must be positive and at most 31 days")
	}
	if !time.Unix(0, w.start.UnixNano()).Equal(w.start) || !time.Unix(0, w.end.UnixNano()).Equal(w.end) {
		return w, errors.New("usage window outside ledger timestamp range")
	}
	return w, nil
}
