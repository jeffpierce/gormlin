package appserver

import (
	"context"
	"log/slog"
)

func logAuthTransition(pid int, from, to, cause string) {
	slog.Info("codex auth state transition", "module", "provider.codex.auth", "pid", pid, "from", from, "to", to, "cause", cause)
}

// logAuthRPC: a request rejected, interrupted or cancelled while auth stays
// ready is an expected outcome (INFO receipt); an RPC that drops auth to
// failed leaves the sign-in unusable until it is re-established (WARN).
func logAuthRPC(pid int, method, from, to, cause, status string) {
	level := slog.LevelInfo
	attrs := []any{"module", "provider.codex.auth", "pid", pid, "method", method, "from", from, "to", to, "cause", cause, "provider_status", status}
	if to == AuthStateFailed {
		level = slog.LevelWarn
		attrs = append(attrs, "effect", "sign-in marked failed; turns on this account fail until it recovers")
	} else {
		attrs = append(attrs, "receipt", true)
	}
	slog.Log(context.Background(), level, "codex auth RPC result", attrs...)
}
