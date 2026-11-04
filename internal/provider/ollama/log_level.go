package ollama

import (
	"log/slog"
	"sync"
)

// rejectionLevel: a 400/409/413/422 refuses this one request and the chat
// shows it (INFO receipt); auth, 5xx, 404 (model missing) and anything else
// are conditions the operator may need to act on (WARN).
func rejectionLevel(status int) slog.Level {
	switch status {
	case 400, 409, 413, 422:
		return slog.LevelInfo
	}
	return slog.LevelWarn
}

var warnedOnce sync.Map

// warnOnce warns on the first occurrence of key (the transition into the
// degraded state) and logs every repeat at DEBUG, so a condition that holds
// for every request does not bury the real problems.
func warnOnce(log *slog.Logger, key, msg string, attrs ...any) {
	if _, repeat := warnedOnce.LoadOrStore(key, struct{}{}); repeat {
		log.Debug(msg+" (repeat)", attrs...)
		return
	}
	log.Warn(msg, attrs...)
}
