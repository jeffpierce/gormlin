package managedbroker

import (
	"errors"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// startupErrorAttrs explains a startup failure at its decision point. The
// broker's cause_type collapses untyped errors to ownership_unconfirmed, so
// without these attributes the real launch error is invisible in the log.
// Typed errors contribute their structured fields; anything else contributes
// a bounded, single-line summary (process launch errors carry no secrets).
func startupErrorAttrs(err error) []any {
	if err == nil {
		return nil
	}
	var typed seam.TypedError
	if errors.As(err, &typed) {
		return []any{"error_code", string(typed.Code), "error_phase", string(typed.Phase),
			"underlying_source", typed.UnderlyingCause.Source, "underlying_type", typed.UnderlyingCause.Type,
			"underlying_reason", typed.UnderlyingCause.Reason, "error_summary", boundedSummary(typed.Message)}
	}
	return []any{"error_summary", boundedSummary(err.Error())}
}

func boundedSummary(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	const limit = 400
	if len(s) > limit {
		s = s[:limit] + "…"
	}
	return s
}
