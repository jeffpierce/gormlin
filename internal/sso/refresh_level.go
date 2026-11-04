package sso

import "log/slog"

// refreshLevel is INFO while a transient refresh failure is being retried, and
// WARN once the failure ends the session.
func refreshLevel(retry bool) slog.Level {
	if retry {
		return slog.LevelInfo
	}
	return slog.LevelWarn
}

func refreshEffect(retry bool) string {
	if retry {
		return "the session stays signed in while the refresh is retried"
	}
	return "the session cannot be kept alive and will end; sign in again"
}
