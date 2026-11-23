package diag

import (
	"log/slog"
	"sync"
)

// verbosity tracks whether logging is "verbose": the level floor is below WARN,
// or any debug module (or `all`) is enabled. It is shared by every handler
// derived from one New, and tells one observer (the file sink slot) when the
// state flips so segment retention can tighten while verbose.
type verbosity struct {
	mu       sync.Mutex
	on       bool
	observer func(bool)
}

// OnVerboseChange registers the single observer called each time the verbose state flips, and once immediately with the
// current state. A later call replaces the earlier observer.
func (h *Handler) OnVerboseChange(observer func(verbose bool)) {
	h.verbose.mu.Lock()
	defer h.verbose.mu.Unlock()
	h.verbose.observer = observer
	if observer != nil {
		observer(h.verbose.on)
	}
}

// Verbose reports the current state: floor below WARN, or a debug module on.
func (h *Handler) Verbose() bool { return h.computeVerbose() }

func (h *Handler) computeVerbose() bool {
	if slog.Level(h.level.Load()) < slog.LevelWarn {
		return true
	}
	selection := h.selection.Load()
	return selection != nil && (selection.all || len(selection.enabled) > 0)
}

// refreshVerbose recomputes the state after a level or module change and
// notifies the observer, under the lock so flips arrive in order, only on a flip.
func (h *Handler) refreshVerbose() {
	v := h.verbose
	v.mu.Lock()
	defer v.mu.Unlock()
	now := h.computeVerbose()
	if v.on == now {
		return
	}
	v.on = now
	if v.observer != nil {
		v.observer(now)
	}
}
