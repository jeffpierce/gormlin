package palace

// projection_unreadable.go — Gormlin-native. How the Store logs a database it
// could not read (absent, uncatalogued, or a snapshot/journal that will not
// decode) without saying it again on every read.
//
// Before this file every failed acquire logged WARN "palace projection source",
// so a corrupt database in a whiff profile WARNed on every turn (68 turns with
// three corrupt .gob files: 272 WARNs, w2miss review). The Store cannot tell a
// failure that heals from one that stays, and it is not the one that loses
// anything: every caller gets projection_unavailable and owns what that costs
// (the whiff's per-database streak, whiff_database_streak.go, owns the one WARN
// by jeff:215). So the Store's line is a per-database transition: the first
// failure, or a changed cause, is INFO; repeats of the same cause are DEBUG
// with a repeat count; the first good read after is one INFO recovered=true.

import (
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
)

// projectionUnreadable is the Store's per-database transition.
type projectionUnreadable struct{ diag.Transition }

// projectionReadFailed logs one failed read of database under its transition.
func (s *Store) projectionReadFailed(operation, database string, started time.Time, err error, extra ...any) {
	if s == nil || s.log == nil {
		return
	}
	cause := err.Error()
	args := projectionDiagnosticArgs(operation, database, Generation{}, started, "unavailable", cause, extra...)
	args = append(args, "effect", "the caller gets projection_unavailable and owns the warning; repeats of this cause log at DEBUG with a count")
	s.unreadable.Fail(s.log, slog.LevelInfo, database, cause, "palace projection source", args...)
}

// projectionReadable ends the failing episode of each database, if it had one.
func (s *Store) projectionReadable(operation string, databases ...string) {
	if s == nil || s.log == nil {
		return
	}
	for _, database := range databases {
		s.unreadable.Recover(s.log, database, "palace projection source", "module", "palace", "operation", operation,
			"database", database, "outcome", "readable")
	}
}
