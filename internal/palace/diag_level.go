package palace

import (
	"context"
	"log/slog"
)

// outcomeLevel maps a Palace operation outcome to its log level. Typed
// refusals are the product working as designed and log as INFO receipts; an
// operation that could not be served is a WARN; a failed write or a corrupt
// snapshot is an ERROR someone must look at.
func outcomeLevel(outcome string) slog.Level {
	switch outcome {
	case "failed", "malformed":
		return slog.LevelError
	case "unavailable", "error":
		return slog.LevelWarn
	default:
		return slog.LevelInfo
	}
}

// logOutcome logs one operation line at the level its outcome deserves.
func logOutcome(log *slog.Logger, outcome, message string, args ...any) {
	level := outcomeLevel(outcome)
	if level == slog.LevelInfo && !hasKey(args, "receipt") {
		args = append(args, "receipt", true)
	}
	log.Log(context.Background(), level, message, args...)
}

// hasKey reports whether a flat key/value list already names key.
func hasKey(args []any, key string) bool {
	for i := 0; i < len(args); i += 2 {
		if name, _ := args[i].(string); name == key {
			return true
		}
	}
	return false
}

// outcomeOf reads the "outcome" attribute out of a flat key/value list.
func outcomeOf(args []any) string {
	for i := 0; i+1 < len(args); i += 2 {
		if key, _ := args[i].(string); key == "outcome" {
			value, _ := args[i+1].(string)
			return value
		}
	}
	return ""
}
