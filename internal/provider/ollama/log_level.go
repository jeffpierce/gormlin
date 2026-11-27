package ollama

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/diag"
)

var warnedOnce diag.Transition

// warnOnce warns on the first occurrence of key and logs repeats at DEBUG, so a
// condition that holds for every request warns once, not on every turn.
func warnOnce(log *slog.Logger, key, msg string, attrs ...any) {
	warnedOnce.Fail(log, slog.LevelWarn, key, "", msg, attrs...)
}
