package heartbeatruntime

import (
	"context"
	"log/slog"
	"sync"
)

const maxFailureNotes = 4096

// failureNotes remembers which scan-driven failures are already reported, so a
// condition that fails on every tick warns once on the transition to failing,
// repeats at DEBUG, and logs recovery at INFO.
type failureNotes struct {
	mu     sync.Mutex
	causes map[string]string
}

// note reports a failure under key: WARN the first time the cause appears,
// DEBUG while it repeats.
func (n *failureNotes) note(log *slog.Logger, key, message, cause string, attrs ...any) {
	n.mu.Lock()
	if n.causes == nil || len(n.causes) >= maxFailureNotes {
		n.causes = map[string]string{}
	}
	prior, seen := n.causes[key]
	n.causes[key] = cause
	n.mu.Unlock()
	attrs = append(attrs, "cause", cause)
	if seen && prior == cause {
		log.Log(context.Background(), slog.LevelDebug, message+" (repeat)", attrs...)
		return
	}
	log.Warn(message, attrs...)
}

// recovered logs at INFO when key was failing and has now succeeded.
func (n *failureNotes) recovered(log *slog.Logger, key, message string, attrs ...any) {
	n.mu.Lock()
	_, seen := n.causes[key]
	delete(n.causes, key)
	n.mu.Unlock()
	if seen {
		log.Info(message, attrs...)
	}
}
