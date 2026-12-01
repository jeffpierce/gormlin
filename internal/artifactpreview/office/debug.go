package office

import (
	"log/slog"
	"time"
)

func debugRender(format string, inputBytes int, started time.Time, result string, err error) {
	if err != nil {
		slog.Debug("office artifact preview failed", "format", format, "input_bytes", inputBytes, "elapsed_ms", time.Since(started).Milliseconds(), "cause", err.Error())
		return
	}
	slog.Debug("office artifact preview rendered", "format", format, "input_bytes", inputBytes, "output", result, "elapsed_ms", time.Since(started).Milliseconds())
}
