package palacecontext

// degraded_outage.go — once-per-outage WARN for "palace automatic context
// degraded" (gormlin:284; gormlin_bugs:545; Prime steer for simc attempt 4).
// Before this every degraded turn logged WARN, so an embedder outage paged on
// every chat message. Now every degraded turn is still logged with all its
// causes, at INFO; the outage's one WARN comes when the streak reaches
// degradedWarnAfter consecutive degraded turns or has lasted degradedWarnSpan,
// and the first prepared turn afterwards logs one INFO recovered line. A
// streak is degraded turns with no prepared turn in between, whatever the
// cause text (jeff:167, 17:29 PT). A turn degraded only because the whiff
// reported itself degraded is counted but never this line's WARN: the whiff's
// own unit event or recall's query-embedding episode already carries that
// outage's one WARN (palace/whiff_outage_owner.go).

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"
)

const (
	degradedWarnAfter  = 3
	degradedWarnSpan   = 30 * time.Second
	degradedCausesKept = 8
)

type degradedOutage struct {
	mu     sync.Mutex
	turns  int
	since  time.Time
	causes []string
	warned bool
}

// fail records one degraded turn and logs it: WARN once per outage, INFO
// otherwise. owned says the turn's WARN is the whiff's or recall's.
func (o *degradedOutage) fail(log *slog.Logger, cause string, owned bool, attrs ...any) {
	o.mu.Lock()
	if o.turns == 0 {
		o.since = time.Now()
	}
	o.turns++
	if !slices.Contains(o.causes, cause) && len(o.causes) < degradedCausesKept {
		o.causes = append(o.causes, cause)
	}
	turns, span, causes := o.turns, time.Since(o.since), slices.Clone(o.causes)
	level := slog.LevelInfo
	if !owned && !o.warned && (turns >= degradedWarnAfter || span >= degradedWarnSpan) {
		level, o.warned = slog.LevelWarn, true
	}
	warned := o.warned
	o.mu.Unlock()
	attrs = append(attrs, "consecutive_degraded", turns, "outage_ms", span.Milliseconds(), "distinct_causes", causes, "outage_warned", warned)
	if owned {
		attrs = append(attrs, "outage_warn_owner", "palace whiff unit or recall query embedding episode")
	}
	log.Log(context.Background(), level, "palace automatic context degraded", attrs...)
}

// degradedTurn logs one degraded turn. A context-meter estimate sends nothing,
// so, like the database read streak (whiff_database_streak.go), it neither
// extends nor ends the outage: its line is DEBUG, never counted.
func (s *Service) degradedTurn(estimate bool, cause string, owned bool, attrs ...any) {
	if estimate {
		attrs = append(attrs, "streak", "not counted: estimate", "degraded_cause", cause)
		s.log.Log(context.Background(), slog.LevelDebug, "palace automatic context degraded", attrs...)
		return
	}
	s.degraded.fail(s.log, cause, owned, attrs...)
}

// recover ends an outage after a prepared turn: one INFO line, only if the
// previous turn was degraded.
func (o *degradedOutage) recover(log *slog.Logger, attrs ...any) {
	o.mu.Lock()
	turns, span, causes, warned := o.turns, time.Since(o.since), o.causes, o.warned
	o.turns, o.since, o.causes, o.warned = 0, time.Time{}, nil, false
	o.mu.Unlock()
	if turns == 0 {
		return
	}
	attrs = append(attrs, "receipt", true, "recovered", true, "degraded_turns", turns, "outage_ms", span.Milliseconds(),
		"distinct_causes", causes, "had_warned", warned)
	log.Log(context.Background(), slog.LevelInfo, "palace automatic context recovered", attrs...)
}

// degradedCause names a degraded turn's first failed arm and its cause type.
func degradedCause(f degradedStages, data contextEnvelope) string {
	switch {
	case f.bootstrap:
		return "bootstrap:" + data.BootstrapCause
	case f.personal:
		return "personal:" + data.PersonalCause
	case f.whiff:
		return "whiff:" + data.WhiffCause
	default:
		return "render"
	}
}
