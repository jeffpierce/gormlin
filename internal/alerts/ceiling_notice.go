package alerts

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// CeilingStop is the rule a parked request reached: its measure, its exact
// lane scope, its limit, its period and the window it counted (for a
// recurring rule, the period the request fell in). The park's owner records
// it with the ceiling event, and it lives in process memory as long as that
// event.
type CeilingStop struct {
	Measure     string // "requests", "time" or "money"
	PolicyID    string
	Limit       string
	Scope       seam.RequestLimitScope
	Period      string
	WindowStart time.Time
	WindowEnd   time.Time
	// Unpriced: a money ceiling held the request because its model has no
	// price, not because the limit was reached.
	Unpriced bool
}

// unpricedReason is the money decision's reason for a request held because
// its model has no price (usage's admission rule).
const unpricedReason = "model_price_unavailable"

// heldDecision is the outcome a usage policy decision carries when its limit
// refused admission.
const heldDecision = "held"

// CeilingStopOf reads the rule that refused a park's request: the first held
// decision among request count, elapsed time and estimated money.
func CeilingStopOf(park seam.PolicyParkView) (CeilingStop, bool) {
	// The decision was made at its CreatedAt, so the period it counted is the
	// one containing that moment (seam.CeilingPeriodAt), as in admission.
	if d := park.RequestPolicy; d != nil && d.Outcome == heldDecision && d.Rule != nil {
		r, q := d.Rule, d.Rule.PeriodQuery(d.CreatedAt)
		return CeilingStop{Measure: "requests", PolicyID: r.PolicyID, Limit: strconv.FormatInt(r.RequestLimit, 10),
			Scope: r.Scope, Period: r.Period, WindowStart: q.WindowStart, WindowEnd: q.WindowEnd}, true
	}
	if d := park.TimePolicy; d != nil && d.Outcome == heldDecision && d.Rule != nil {
		r, q := d.Rule, d.Rule.PeriodQuery(d.CreatedAt)
		return CeilingStop{Measure: "time", PolicyID: r.PolicyID, Limit: strconv.FormatInt(r.LimitMilliseconds, 10),
			Scope: r.Scope, Period: r.Period, WindowStart: q.WindowStart, WindowEnd: q.WindowEnd}, true
	}
	if d := park.MoneyPolicy; d != nil && d.Outcome == heldDecision && d.Rule != nil {
		r, q := d.Rule, d.Rule.PeriodQuery(d.CreatedAt)
		return CeilingStop{Measure: "money", PolicyID: r.PolicyID, Limit: r.LimitAmount + " " + r.Currency,
			Scope: r.Scope, Period: r.Period, WindowStart: q.WindowStart, WindowEnd: q.WindowEnd,
			Unpriced: d.Reason == unpricedReason}, true
	}
	return CeilingStop{}, false
}

// key: every park under one rule, limit and window is one ceiling stop, and a
// ceiling stop is one toast. A raised limit, a new window or a recurring
// rule's next period is a new stop, and so is a hold for a missing price.
func (c CeilingStop) key() string {
	measure := c.Measure
	if c.Unpriced {
		measure += ":unpriced"
	}
	return measure + "\x00" + c.PolicyID + "\x00" + c.Limit + "\x00" + c.WindowStart.UTC().Format(time.RFC3339Nano)
}

// RecordCeilingStop records a ceiling event with the rule it reached. The rule
// is stored first, so no delivery sees the event without it.
func (s *Store) RecordCeilingStop(event seam.AlertEvent, stop CeilingStop) {
	if event.ID != "" {
		s.mu.Lock()
		s.ceilings[event.ID] = stop
		s.mu.Unlock()
	}
	s.Record(event)
}

func (s *Store) ceilingStop(eventID string) (CeilingStop, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stop, ok := s.ceilings[eventID]
	return stop, ok
}

// periodWord names a rule's window as its period: hourly, daily, weekly,
// monthly, or "N-hour"; empty for a window shorter than an hour. The spans are
// the ones the ceilings table labels.
func periodWord(start, end time.Time) string {
	hours := end.Sub(start).Hours()
	switch {
	case hours <= 0:
		return ""
	case math.Abs(hours-1) < 0.05:
		return "hourly"
	case math.Abs(hours-24) < 1:
		return "daily"
	case math.Abs(hours-168) < 2:
		return "weekly"
	case math.Abs(hours-720) < 24 || math.Abs(hours-744) < 24:
		return "monthly"
	case hours >= 1:
		return fmt.Sprintf("%d-hour", int(math.Round(hours)))
	}
	return ""
}

// recurringWord names a recurring rule by its period; a rule with no period is
// named from its window's length (periodWord).
var recurringWord = map[string]string{seam.CeilingPeriodDay: "daily", seam.CeilingPeriodWeek: "weekly", seam.CeilingPeriodMonth: "monthly"}

// ceilingNotice words a ceiling stop in the past tense and with no figure: the
// ceilings table owns the numbers. lane is the lane's name, or empty. A parked
// request waits for the operator's ruling, so the body says that and nothing
// about work finishing.
func ceilingNotice(stop CeilingStop, found bool, lane string) (title, body string) {
	// A model with no price did not reach the ceiling: the notice names the
	// model and the missing price, which is what the person can act on.
	if found && stop.Unpriced {
		model := stop.Scope.VendorModelID
		switch {
		case model != "":
		case lane != "":
			model = "a model on " + lane
		default:
			model = "a model"
		}
		return "No published price for " + model,
			"Its money ceiling can't measure it, so requests to it are held until you rule on them."
	}
	if lane == "" {
		lane = "A lane"
	}
	title = lane + " reached its ceiling"
	period := recurringWord[stop.Period]
	if period == "" && stop.Period == "" {
		period = periodWord(stop.WindowStart, stop.WindowEnd)
	}
	if found && period != "" {
		title = lane + " reached its " + period + " ceiling"
	}
	return title, "New requests to this lane are held until you rule on them."
}

// LaneName is the name of the account a ceiling's lane bills to (its label,
// else its short name), or the lane's model when that account is not in the
// saved configuration.
func (a *Authority) LaneName(ctx context.Context, scope seam.RequestLimitScope) string {
	if a == nil || a.config == nil {
		return scope.VendorModelID
	}
	view, err := a.config.ReadConfig(ctx)
	if err != nil {
		a.log.Info("alerts lane name unavailable", "module", "alerts", "account_id", scope.AccountID, "decision", "model_id_used", "cause", err.Error())
		return scope.VendorModelID
	}
	for _, account := range view.Accounts {
		if account.AccountID != scope.AccountID {
			continue
		}
		if account.Label != "" {
			return account.Label
		}
		if account.Shortname != "" {
			return account.Shortname
		}
	}
	return scope.VendorModelID
}
