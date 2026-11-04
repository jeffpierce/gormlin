package runartifacts

import (
	"context"
	"fmt"
)

// warnOnTransition logs a degraded-evidence condition that re-observes on every
// refresh: WARN when the cause under key first appears or changes, DEBUG while
// it repeats. clearNoted logs recovery at INFO once the condition ends.
func (s *Store) warnOnTransition(ctx context.Context, key, message string, attrs ...any) {
	attrs = append(attrs, "effect", "run evidence may be incomplete")
	if prior, ok := s.noted.Swap(key, fmt.Sprint(attrs...)); ok && prior == fmt.Sprint(attrs...) {
		s.log.DebugContext(ctx, message+" (repeat)", attrs...)
		return
	}
	s.log.WarnContext(ctx, message, attrs...)
}

func (s *Store) clearNoted(ctx context.Context, key, message string, attrs ...any) {
	if _, ok := s.noted.LoadAndDelete(key); ok {
		s.log.InfoContext(ctx, message, attrs...)
	}
}
