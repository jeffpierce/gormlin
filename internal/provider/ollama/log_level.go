package ollama

import (
	"log/slog"
	"sync"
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
