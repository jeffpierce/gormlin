package heartbeat

import (
	"strings"
	"testing"
	"time"
)

func mustTiming(t *testing.T, interval int64, cron string) Timing {
	t.Helper()
	tm, err := NewTiming(interval, cron, nil)
	if err != nil {
		t.Fatal(err)
	}
	return tm
}

func TestCronNext(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip("no tz database")
	}
	at := func(loc *time.Location, y int, m time.Month, d, h, mi int) time.Time {
		return time.Date(y, m, d, h, mi, 0, 0, loc)
	}
	utc := time.UTC
	cases := []struct {
		expr  string
		after time.Time
		want  time.Time
	}{
		{"* * * * *", at(utc, 2026, 10, 30, 12, 0), at(utc, 2026, 10, 30, 12, 1)},
		{"*/15 * * * *", at(utc, 2026, 10, 30, 12, 15), at(utc, 2026, 10, 30, 12, 30)},
		{"30 9 * * 1-5", at(utc, 2026, 10, 30, 10, 0), at(utc, 2026, 11, 2, 9, 30)}, // Fri -> Mon
		{"0 0 1,15 * *", at(utc, 2026, 10, 30, 0, 0), at(utc, 2026, 11, 1, 0, 0)},
		{"0 12 * * 0", at(utc, 2026, 10, 30, 0, 0), at(utc, 2026, 11, 1, 12, 0)}, // Sunday
		{"0 0 13 * 5", at(utc, 2026, 10, 30, 0, 0), at(utc, 2026, 11, 6, 0, 0)},  // dom OR dow: Fri 6th
		{"0 0 29 2 *", at(utc, 2026, 3, 1, 0, 0), at(utc, 2028, 2, 29, 0, 0)},
		{"10-20/5 8 * * *", at(utc, 2026, 10, 30, 8, 10), at(utc, 2026, 10, 30, 8, 15)},
		{"5/20 * * * *", at(utc, 2026, 10, 30, 8, 5), at(utc, 2026, 10, 30, 8, 25)},
		{"30 2 * * *", at(ny, 2026, 3, 7, 3, 0), at(ny, 2026, 3, 9, 2, 30)},   // 2:30 skipped on spring-forward day
		{"30 1 * * *", at(ny, 2026, 11, 1, 0, 0), at(ny, 2026, 11, 1, 1, 30)}, // fall back: fires once
	}
	for _, c := range cases {
		cr, err := ParseCron(c.expr)
		if err != nil {
			t.Fatalf("%q: %v", c.expr, err)
		}
		got, err := cr.Next(c.after)
		if err != nil || !got.Equal(c.want) {
			t.Errorf("%q after %v: got %v, %v; want %v", c.expr, c.after, got, err, c.want)
		}
	}
	cr, _ := ParseCron("30 1 * * *")
	first, _ := cr.Next(at(ny, 2026, 11, 1, 0, 0))
	second, _ := cr.Next(first)
	if !second.Equal(at(ny, 2026, 11, 2, 1, 30)) {
		t.Errorf("fall-back repeat fired twice: %v", second)
	}
}

func TestCronRejects(t *testing.T) {
	for _, expr := range []string{"", "* * * *", "* * * * * *", "60 * * * *", "* 24 * * *", "* * 0 * *", "* * * 13 *", "* * * * 7", "5-1 * * * *", "*/0 * * * *", "a * * * *", "@daily"} {
		if _, err := ParseCron(expr); err == nil || !strings.Contains(err.Error(), "5 space-separated fields") {
			t.Errorf("%q: want shape rejection, got %v", expr, err)
		}
	}
	if _, err := NewTiming(60, "* * * * *", nil); err == nil {
		t.Error("both interval and cron accepted")
	}
	if _, err := NewTiming(0, "", nil); err == nil {
		t.Error("neither interval nor cron accepted")
	}
	if _, err := NewTiming(0, "0 0 31 2 *", nil); err == nil || !strings.Contains(err.Error(), "never fires") {
		t.Errorf("impossible date accepted: %v", err)
	}
}
