package singleinstance

import (
	"context"
	"log/slog"
	"sync/atomic"
)

// acceptFailing keeps a persistent accept failure, which retries every 100 ms,
// to one WARN on the transition into failing; repeats log at debug and the
// next good connection logs recovery at info.
var acceptFailing atomic.Bool

func (h *Holder) logAcceptFailed(attrs ...any) {
	level := slog.LevelDebug
	if acceptFailing.CompareAndSwap(false, true) {
		level = slog.LevelWarn
	}
	h.log.Log(context.Background(), level, "single instance accept failed", append(attrs, "module", "singleinstance",
		"root_key", h.names.Key, "effect", "a second launch cannot hand its request to this instance")...)
}

func (h *Holder) logAcceptRecovered() {
	if acceptFailing.CompareAndSwap(true, false) {
		h.log.Info("single instance accept recovered", "module", "singleinstance", "root_key", h.names.Key)
	}
}
