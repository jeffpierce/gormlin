package palacecontext

// whiff_database_streak.go — one database's whiff read failures, logged by
// Jeff's streak rule (jeff:215): a streak is consecutive turns on which the
// database failed with no clean read between, whatever the cause text. Each
// failure is INFO (this happened); the 3rd failure, or the first one 30 s or
// more into the streak, is the one WARN (this is about to break); every
// failure after it is INFO again; the first clean read is one INFO
// "recovered". A failure that heals by itself never WARNs. The other
// databases' hits are not touched by any of it (palace
// whiff_pipeline_databases.go).

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	whiffStreakWarnFailures = 3
	whiffStreakWarnAfter    = 30 * time.Second
)

type whiffDatabaseStreak struct {
	failures int
	since    time.Time
	cause    string
	warned   bool
}

// whiffDatabaseStreaks holds every database's open streak. A streak closes on
// the database's first clean read, so the map holds only failing databases.
type whiffDatabaseStreaks struct {
	mu   sync.Mutex
	now  func() time.Time
	open map[string]*whiffDatabaseStreak
}

// observe logs one turn's per-database outcome: failures by database (cause),
// and the databases read cleanly. uncounted names why this outcome is not the
// turn's own read: a context-meter estimate sends nothing, and a turn whose
// own query was skipped read only for the previous-turn supplement, which
// adds no WARN to a turn (w2ctx2 review a5). Its failures log at DEBUG and it
// neither extends nor closes a streak.
func (s *whiffDatabaseStreaks) observe(ctx context.Context, log *slog.Logger, conversation seam.OpaqueID, uncounted string, failures map[string]string, read []string) {
	if uncounted != "" {
		for _, name := range slices.Sorted(maps.Keys(failures)) {
			msg, effect := whiffDatabaseFailureText(failures[name])
			log.Debug(msg, "module", "palace", "decision_point", "palace_context_whiff", "conversation_id", conversation,
				"database", name, "cause_type", failures[name], "streak", "not counted: "+uncounted, "effect", effect)
		}
		return
	}
	now := time.Now
	if s.now != nil {
		now = s.now
	}
	at := now()
	names := make([]string, 0, len(failures))
	for name := range failures {
		names = append(names, name)
	}
	slices.Sort(names)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.open == nil {
		s.open = map[string]*whiffDatabaseStreak{}
	}
	for _, name := range names {
		streak := s.open[name]
		if streak == nil {
			streak = &whiffDatabaseStreak{since: at}
			s.open[name] = streak
		}
		streak.failures++
		prior := streak.cause
		streak.cause = failures[name]
		level, held := slog.LevelInfo, at.Sub(streak.since)
		if !streak.warned && (streak.failures >= whiffStreakWarnFailures || held >= whiffStreakWarnAfter) {
			level, streak.warned = slog.LevelWarn, true
		}
		msg, effect := whiffDatabaseFailureText(streak.cause)
		log.Log(ctx, level, msg, "module", "palace", "decision_point", "palace_context_whiff",
			"conversation_id", conversation, "database", name, "cause_type", streak.cause, "prior_cause", prior,
			"streak_failures", streak.failures, "streak_ms", held.Milliseconds(), "streak_warned", streak.warned,
			"warn_rule", "3rd consecutive failure or 30 s", "effect", effect)
	}
	for _, name := range read {
		streak := s.open[name]
		if streak == nil {
			continue
		}
		delete(s.open, name)
		log.Info("palace whiff database recovered", "module", "palace", "decision_point", "palace_context_whiff",
			"conversation_id", conversation, "database", name, "prior_cause", streak.cause, "streak_failures", streak.failures,
			"streak_ms", at.Sub(streak.since).Milliseconds(), "receipt", true, "recovered", true)
	}
}

// streakUncounted is why a whiff's database outcome is not the turn's own
// read ("" when it is). With no own query, the observation NewStoreWhiff
// holds is the previous-turn query's stand-in (runWhiffQueries).
func streakUncounted(req WhiffRequest) string {
	switch {
	case req.Estimate:
		return "estimate"
	case req.Prompt == "":
		return "previous_turn_query_only"
	}
	return ""
}

// whiffDatabaseFailureText is the line for one database's cause: a database
// searched anchor-only still gave its exact-match hits, so it is degraded,
// not missing.
func whiffDatabaseFailureText(cause string) (msg, effect string) {
	if cause == palace.WhiffDatabaseCauseDegraded {
		return "palace whiff database retrieval degraded",
			"this database was searched anchor-only (exact matches); its meaning-only matches are missing from this turn's whiffs; the other databases' hits are unaffected"
	}
	return "palace whiff database read failed",
		"this database's memories are missing from this turn's whiffs; the other databases' hits are unaffected"
}
