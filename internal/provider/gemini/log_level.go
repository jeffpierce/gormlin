package gemini

import "log/slog"

// rejectionLevel: a 400/409/413/422 refuses this one request and the chat
// shows it (INFO receipt); auth, quota, 5xx and unclassified statuses are
// provider-side conditions the operator may need to act on (WARN).
func rejectionLevel(status int) slog.Level {
	switch status {
	case 400, 409, 413, 422:
		return slog.LevelInfo
	}
	return slog.LevelWarn
}
