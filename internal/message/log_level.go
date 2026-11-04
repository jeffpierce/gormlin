package message

import (
	"log/slog"
	"strings"

	"github.com/jeffpierce/gormlin/internal/routing"
)

// warnWhen returns WARN when the outcome needs the operator's attention and
// INFO when it is an expected outcome the product reports where they acted.
func warnWhen(needsAttention bool) slog.Level {
	if needsAttention {
		return slog.LevelWarn
	}
	return slog.LevelInfo
}

// memberDependencyProblem reports whether a pool member cannot run because a
// dependency failed (signed out, rejected credentials, rate limited) as
// opposed to the operator's own configuration.
func memberDependencyProblem(_ *currentRouteSelection, reason string) bool {
	lower := strings.ToLower(reason)
	for _, marker := range []string{"rate_limited", "rate-limited", "credential", "auth", "signed_out", "signed-out"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// memberEffect says what a pool member that cannot run does to the turn.
func memberEffect(pool routing.Pool, n, total int) string {
	if pool.FallbackEnabled() && n < total-1 {
		return "the next pool member is tried"
	}
	return "no further pool member is tried; the turn fails and the chat says why"
}
