package anthropic

import (
	"context"
	"log/slog"
)

// unavailable logs a resolve failure on the transition into that reason: the
// first report is a WARN, the same reason repeating (every request retries the
// resolve) is DEBUG, and a later success logs recovery at INFO. Caller holds r.mu.
func (r *Resolver) unavailable(reason string, extra ...any) {
	level, effect := slog.LevelWarn, "requests through this subscription fail until the sign-in file is usable"
	switch {
	case reason == "context_cancelled":
		level = slog.LevelDebug
	case reason == "nil_context":
		level, effect = slog.LevelError, "this resolve was refused; a caller passed no context"
	case reason == "refresh_persist_failed":
		level, effect = slog.LevelError, "the refreshed sign-in was not written back; requests through this subscription fail"
	case r.lastUnavailable == reason:
		level = slog.LevelDebug
	}
	r.lastUnavailable = reason
	args := append([]any{"module", "credential", "reference", string(r.reference), "source", "file", "path", r.credPath,
		"reason", reason, "effect", effect}, extra...)
	r.log.Log(context.Background(), level, "credential unavailable", args...)
}

// available logs recovery once, after a reported failure.
func (r *Resolver) available() {
	if r.lastUnavailable != "" {
		r.log.Info("credential available again", "module", "credential", "reference", string(r.reference),
			"source", "file", "path", r.credPath, "prior_reason", r.lastUnavailable)
		r.lastUnavailable = ""
	}
}
