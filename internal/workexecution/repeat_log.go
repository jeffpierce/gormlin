package workexecution

import (
	"context"
	"log/slog"
	"sync"
)

// failureNotes remembers which tick-driven failures are already reported, so a
// condition that fails on every reconcile pass logs once at its real level on
// the transition to failing, repeats at DEBUG, and logs recovery at INFO.
type failureNotes struct {
	mu     sync.Mutex
	causes map[string]string
}

func (n *failureNotes) note(log *slog.Logger, level slog.Level, key, message, cause string, attrs ...any) {
	n.mu.Lock()
	if n.causes == nil || len(n.causes) >= maxCacheEntries {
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
	log.Log(context.Background(), level, message, attrs...)
}

func (n *failureNotes) recovered(log *slog.Logger, key, message string, attrs ...any) {
	n.mu.Lock()
	_, seen := n.causes[key]
	delete(n.causes, key)
	n.mu.Unlock()
	if seen {
		log.Info(message, attrs...)
	}
}
