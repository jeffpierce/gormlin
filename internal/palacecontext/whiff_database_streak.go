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
	"slices"
	"sync"
	"time"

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
// and the databases read cleanly.
func (s *whiffDatabaseStreaks) observe(ctx context.Context, log *slog.Logger, conversation seam.OpaqueID, failures map[string]string, read []string) {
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
		log.Log(ctx, level, "palace whiff database read failed", "module", "palace", "decision_point", "palace_context_whiff",
			"conversation_id", conversation, "database", name, "cause_type", streak.cause, "prior_cause", prior,
			"streak_failures", streak.failures, "streak_ms", held.Milliseconds(), "streak_warned", streak.warned,
			"warn_rule", "3rd consecutive failure or 30 s", "effect", "this database's memories are missing from this turn's whiffs; the other databases' hits are unaffected")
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
