package openaicompat

import "log/slog"

// hostErrorLevel: only a 413 (oversized input shown in chat) is an INFO receipt.
// A 400, 409 or 422 usually means our request was malformed, a defect the
// operator must see; auth, quota, rate limit, 5xx and the rest are WARN too.
func hostErrorLevel(status int) slog.Level {
	switch status {
	case 413:
		return slog.LevelInfo
	}
	return slog.LevelWarn
}
