package seam

import "time"

// A ceiling's period says how often its count starts again inside its window.
// No period (the empty string) is one count over the whole window, which is
// what every rule saved without a period means.
const (
	CeilingPeriodDay   = "day"
	CeilingPeriodWeek  = "week"
	CeilingPeriodMonth = "month"
)

// ValidCeilingPeriod reports whether p is a period a ceiling can repeat on.
func ValidCeilingPeriod(p string) bool {
	return p == "" || p == CeilingPeriodDay || p == CeilingPeriodWeek || p == CeilingPeriodMonth
}

// CeilingPeriodAt is the one rule for which period of a ceiling a moment falls
// in. Periods are anchored at the window's start, in UTC: day k is
// [start + k days, start + k+1 days), a week is seven days, and month k starts
// on the start's day of the month (the month's last day when it is shorter) at
// the start's time of day, computed from the start every time so a rule
// anchored on the 31st returns to the 31st after a short month. The period is
// clipped to [start, end). A moment before the window falls in its first
// period and one at or after its end in its last. With no period, or a window
// that is not positive, the result is the window itself.
func CeilingPeriodAt(period string, start, end, at time.Time) (from, to time.Time) {
	start, end, at = start.UTC(), end.UTC(), at.UTC()
	if !start.Before(end) {
		return start, end
	}
	if at.Before(start) {
		at = start
	}
	if !at.Before(end) {
		at = end.Add(-time.Nanosecond)
	}
	switch period {
	case CeilingPeriodDay, CeilingPeriodWeek:
		days := 1
		if period == CeilingPeriodWeek {
			days = 7
		}
		k := wholeSecondsBetween(start, at) / int64(days*86400)
		from = start.AddDate(0, 0, int(k)*days)
		to = from.AddDate(0, 0, days)
	case CeilingPeriodMonth:
		k := (at.Year()-start.Year())*12 + int(at.Month()) - int(start.Month())
		from = monthAnchor(start, k)
		if from.After(at) {
			k--
			from = monthAnchor(start, k)
		}
		to = monthAnchor(start, k+1)
	default:
		return start, end
	}
	if to.After(end) {
		to = end
	}
	return from, to
}

// wholeSecondsBetween is the floor of (b - a) in seconds for b at or after a,
// exact for any span.
func wholeSecondsBetween(a, b time.Time) int64 {
	secs := b.Unix() - a.Unix()
	if b.Nanosecond() < a.Nanosecond() {
		secs--
	}
	return secs
}

// monthAnchor is the start of month k of a monthly ceiling anchored at start.
func monthAnchor(start time.Time, k int) time.Time {
	months := int(start.Month()) - 1 + k
	year := start.Year() + months/12
	month := months % 12
	if month < 0 {
		month += 12
		year--
	}
	day := start.Day()
	if last := time.Date(year, time.Month(month+2), 0, 0, 0, 0, 0, time.UTC).Day(); day > last {
		day = last
	}
	return time.Date(year, time.Month(month+1), day, start.Hour(), start.Minute(), start.Second(), start.Nanosecond(), time.UTC)
}

// PeriodQuery is what a request ceiling measures at a moment: its lane over
// the period that contains at.
func (r RequestLimitRule) PeriodQuery(at time.Time) RequestPolicyQuery {
	from, to := CeilingPeriodAt(r.Period, r.WindowStart, r.WindowEnd, at)
	return RequestPolicyQuery{Scope: r.Scope, WindowStart: from, WindowEnd: to}
}

// PeriodQuery is what an elapsed-time ceiling measures at a moment.
func (r TimeLimitRule) PeriodQuery(at time.Time) TimePolicyQuery {
	from, to := CeilingPeriodAt(r.Period, r.WindowStart, r.WindowEnd, at)
	return TimePolicyQuery{Scope: r.Scope, WindowStart: from, WindowEnd: to}
}

// PeriodQuery is what an estimated-money ceiling measures at a moment.
func (r MoneyLimitRule) PeriodQuery(at time.Time) MoneyPolicyQuery {
	from, to := CeilingPeriodAt(r.Period, r.WindowStart, r.WindowEnd, at)
	return MoneyPolicyQuery{RequestPolicyQuery: RequestPolicyQuery{Scope: r.Scope, WindowStart: from, WindowEnd: to}, Currency: r.Currency}
}

// InPeriod answers a query that names a period (sent by a view that holds only
// the saved rule) with the one period containing at. The result carries that
// period's window and keeps the period, so the reply says which kind of period
// it measured. A reader resolves a query once, at its entry; PeriodQuery
// results carry no period because they are already resolved.
func (q RequestPolicyQuery) InPeriod(at time.Time) RequestPolicyQuery {
	if q.Period == "" {
		return q
	}
	q.WindowStart, q.WindowEnd = CeilingPeriodAt(q.Period, q.WindowStart, q.WindowEnd, at)
	return q
}
