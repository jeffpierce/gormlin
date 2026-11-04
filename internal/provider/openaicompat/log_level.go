package openaicompat

import "log/slog"

// hostErrorLevel: a 400/409/413/422 refuses this one request and the chat shows
// it (INFO receipt); auth, rate limit, 5xx and an error object inside a 200
// are host conditions the operator may need to act on (WARN).
func hostErrorLevel(status int) slog.Level {
	switch status {
	case 400, 409, 413, 422:
		return slog.LevelInfo
	}
	return slog.LevelWarn
}
