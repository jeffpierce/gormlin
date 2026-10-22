package appserver

import "log/slog"

func logAuthTransition(pid int, from, to, cause string) {
	slog.Info("codex auth state transition", "module", "provider.codex.auth", "pid", pid, "from", from, "to", to, "cause", cause)
}

func logAuthRPC(pid int, method, from, to, cause, status string) {
	slog.Warn("codex auth RPC result", "module", "provider.codex.auth", "pid", pid, "method", method, "from", from, "to", to, "cause", cause, "provider_status", status)
}
