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
