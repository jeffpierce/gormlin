package openai

import (
	"log/slog"
	"sync"
)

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

var warnedOnce sync.Map

// warnOnce warns on the first occurrence of key and logs repeats at DEBUG, so
// a setting that is ignored on every request warns once, not on every turn.
func warnOnce(log *slog.Logger, key, msg string, attrs ...any) {
	if _, repeat := warnedOnce.LoadOrStore(key, struct{}{}); repeat {
		log.Debug(msg+" (repeat)", attrs...)
		return
	}
	log.Warn(msg, attrs...)
}
