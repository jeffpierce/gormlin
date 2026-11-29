package diag

import "log/slog"

// Verbose reports whether logging is verbose: the level floor is below WARN, or a debug module (or `all`) is on.
// It is information for receipts only. It no longer changes how long logs are kept: retention is the configured
// age and budget at every level (Jeff, 2026-11-29 ~12:27 PT: 'so we log so much so fast they roll before they can
// be used to troubleshoot which defeats the purpose of logging'; gormlin_bugs:411).
func (h *Handler) Verbose() bool {
	if slog.Level(h.level.Load()) < slog.LevelWarn {
		return true
	}
	selection := h.selection.Load()
	return selection != nil && (selection.all || len(selection.enabled) > 0)
}
