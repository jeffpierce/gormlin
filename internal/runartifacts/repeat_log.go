package runartifacts

import (
	"fmt"
	"log/slog"
)

// warnOnTransition logs a degraded-evidence condition that re-observes on every
// refresh: WARN when the evidence under key first appears or changes, DEBUG
// while it repeats. The condition's own attributes identify the episode.
func (s *Store) warnOnTransition(key, message string, attrs ...any) {
	attrs = append(attrs, "effect", "run evidence may be incomplete")
	s.noted.Fail(s.log, slog.LevelWarn, key, fmt.Sprint(attrs...), message, attrs...)
}

// deferOnMove is warnOnTransition's INFO counterpart for a transcript that moved
// while it was being exported. dagcontrol's evidence refresh cycles through
// every retained run and resolves its targets afresh each pass, so a later
// refresh exports the moved coordinate; its "recovered" receipt shows that.
func (s *Store) deferOnMove(key, message string, attrs ...any) {
	attrs = append(attrs, "receipt", true, "effect", "exported by the next evidence refresh, which re-reads the moved coordinate")
	s.noted.Fail(s.log, slog.LevelInfo, key, fmt.Sprint(attrs...), message, attrs...)
}
