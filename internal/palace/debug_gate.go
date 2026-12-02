package palace

// debug_gate.go - Gormlin-native; nothing ported. The one answer palace code
// asks before it builds a DEBUG payload: does this logger keep palace DEBUG.

import (
	"context"
	"log/slog"
)

// palaceDebugEnabled reports whether log keeps DEBUG records of module palace.
// Boot's handler (internal/diag Handler) answers Enabled true at every level
// and filters by module in Handle, so a gate on Enabled alone builds the
// payload whenever any module's DEBUG is on, or none; its ModuleEnabled asks
// the live module selection. A handler without ModuleEnabled is asked Enabled.
// A nil logger keeps nothing.
func palaceDebugEnabled(ctx context.Context, log *slog.Logger) bool {
	if log == nil {
		return false
	}
	if handler, ok := log.Handler().(interface{ ModuleEnabled(string, slog.Level) bool }); ok {
		return handler.ModuleEnabled("palace", slog.LevelDebug)
	}
	return log.Enabled(ctx, slog.LevelDebug)
}
