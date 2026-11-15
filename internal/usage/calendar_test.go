package usage

import (
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCalendarDSTAndHostToday(t *testing.T) {
	local, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 9, 18, 1, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		date, zone, wantDate, start, end string
		hours                            float64
	}{
		{"2026-03-08", "local", "2026-03-08", "2026-03-08T08:00:00Z", "2026-03-09T07:00:00Z", 23},
		{"2026-11-01", "local", "2026-11-01", "2026-11-01T07:00:00Z", "2026-11-02T08:00:00Z", 25},
		{"2026-03-08", "UTC", "2026-03-08", "2026-03-08T00:00:00Z", "2026-03-09T00:00:00Z", 24},
		{"today", "local", "2026-09-17", "2026-09-17T07:00:00Z", "2026-09-18T07:00:00Z", 24},
	} {
		t.Run(c.date+"/"+c.zone, func(t *testing.T) {
			w, err := resolveCalendar(seam.UsageSummaryRequest{CalendarDate: c.date, CalendarTimezone: c.zone}, now, local)
			if err != nil {
				t.Fatal(err)
			}
			if w.date != c.wantDate || w.zone != c.zone || w.start.Format(time.RFC3339) != c.start || w.end.Format(time.RFC3339) != c.end || w.end.Sub(w.start).Hours() != c.hours {
				t.Fatalf("unexpected resolved calendar: %+v", w)
			}
		})
	}
	legacy, err := resolveCalendar(seam.UsageSummaryRequest{}, now, local)
	if err != nil {
		t.Fatal(err)
	}
	if legacy.date != "2026-09-18" || legacy.zone != "UTC" || legacy.label != "UTC" {
		t.Fatalf("legacy UTC default changed: %+v", legacy)
	}
	explicit, err := resolveCalendar(seam.UsageSummaryRequest{WindowStart: &legacy.start, WindowEnd: &legacy.end}, now, local)
	if err != nil {
		t.Fatal(err)
	}
	if explicit.date != "" || explicit.zone != "" || explicit.start != legacy.start || explicit.end != legacy.end {
		t.Fatalf("explicit UTC bounds changed: %+v", explicit)
	}
	if queryScope(seam.UsageFilter{}, legacy) != queryScope(seam.UsageFilter{}, explicit) {
		t.Fatal("equivalent legacy UTC pagination scope changed")
	}
}

func TestCalendarRejectsInvalidAndUnpinnedPages(t *testing.T) {
	now := time.Now().UTC()
	bound := now
	for _, q := range []seam.UsageSummaryRequest{
		{CalendarDate: "2026-02-30", CalendarTimezone: "UTC"},
		{CalendarDate: "2026-2-03", CalendarTimezone: "UTC"},
		{CalendarDate: "2026-09-18"},
		{CalendarTimezone: "local"},
		{CalendarDate: "today", CalendarTimezone: "browser"},
		{CalendarDate: "today", CalendarTimezone: "local", WindowStart: &bound},
		{CalendarDate: "today", CalendarTimezone: "local", Cursor: "page"},
		{CalendarDate: "0001-01-01", CalendarTimezone: "UTC"},
	} {
		if _, err := resolveCalendar(q, now, time.UTC); err == nil {
			t.Errorf("invalid calendar accepted: %+v", q)
		}
	}
	w, err := resolveCalendar(seam.UsageSummaryRequest{CalendarDate: "2026-09-18", CalendarTimezone: "UTC"}, now, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	scope := queryScope(seam.UsageFilter{}, w)
	last := seam.UsageAttribution{AdmittedAt: w.start.Add(time.Hour), AttemptID: "attempt-25"}
	cursor := writeCursor(last, scope)
	q := seam.UsageSummaryRequest{Cursor: cursor, ExpectedRevision: "7"}
	after, err := readCursor(q, scope)
	if err != nil || after == nil || after.AttemptID != last.AttemptID || !after.AdmittedAt.Equal(last.AdmittedAt) {
		t.Fatalf("valid keyset page: %+v %v", after, err)
	}
	if behindCursor(last, after) || behindCursor(seam.UsageAttribution{AdmittedAt: last.AdmittedAt.Add(time.Second), AttemptID: "new"}, after) {
		t.Fatal("keyset repeated the last row or included a new arrival ahead of it")
	}
	if !behindCursor(seam.UsageAttribution{AdmittedAt: last.AdmittedAt, AttemptID: "attempt-24"}, after) ||
		behindCursor(seam.UsageAttribution{AdmittedAt: last.AdmittedAt, AttemptID: "attempt-26"}, after) {
		t.Fatal("keyset did not use descending attempt id to break admission-time ties")
	}
	if _, err := readCursor(q, queryScope(seam.UsageFilter{AccountID: "other-account"}, w)); err == nil {
		t.Fatal("changed account accepted old cursor")
	}
	later := w
	later.start = later.start.AddDate(0, 0, 1)
	later.end = later.end.AddDate(0, 0, 1)
	if _, err := readCursor(q, queryScope(seam.UsageFilter{}, later)); err == nil {
		t.Fatal("changed day accepted old cursor")
	}
}
