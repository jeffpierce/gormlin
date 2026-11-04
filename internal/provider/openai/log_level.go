package openai

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/diag"
)

// rejectionLevel: only a 413 (oversized input shown in chat) is an INFO receipt.
// A 400, 409 or 422 usually means our request was malformed, a defect the
// operator must see; auth, quota, rate limit, 5xx and the rest are WARN too.
func rejectionLevel(status int) slog.Level {
	switch status {
	case 413:
		return slog.LevelInfo
	}
	return slog.LevelWarn
}

var warnedOnce diag.Transition

// warnOnce warns on the first occurrence of key and logs repeats at DEBUG, so a
// condition that holds for every request warns once, not on every turn.
func warnOnce(log *slog.Logger, key, msg string, attrs ...any) {
	warnedOnce.Fail(log, slog.LevelWarn, key, "", msg, attrs...)
}
