package palace

// projection_diagnostics.go — the typed errors and the one diagnostic the
// projection seam emits.
//
// Gormlin-native file, written by the Store owner. The failure vocabulary is
// projection.go's Cause* set: projection_stale is ERR-GENERATION-STALE and the
// rest are ERR-ROUTE-UNAVAILABLE told apart by cause. A caller defect (an
// invalid database name, an empty or duplicated view set, an incomplete
// cohort) is a refusal with its own cause and never one of the seam's states.

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// projectionError is the one typed error every refusal routed through the
// projection seam is built from — index coverage, citations, crosslink follow and
// query, authority, similarity, recall, bootstrap, maintenance audit and repair,
// and the seam's own source/view/vector paths all reach it through itself or
// through projectionUnavailable/projectionRefused below, which is why filling
// CauseType here covers every stage.
//
// CauseType and UnderlyingCause.Type are DISTINCT fields
// (internal/seam/errors.go:139-147): the second is this stage's own token and is
// what the diagnostics log, the first is the closed wire classification
// the wire contract asks the producer to supply. No boundary composes it. projection_error_cause.go holds the table.
func projectionError(code seam.Code, phase seam.Phase, retry seam.Retryability, message, cause string) error {
	return seam.TypedError{Code: code, Phase: phase, Retryability: retry, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction, Message: message,
		CauseType:       projectionRefusalCause(code, phase, cause),
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/palace", Type: cause, Message: cause}}
}

func projectionUnavailable(message, cause string) error {
	return projectionError(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetryExplicitPolicyOnly, message, cause)
}

func projectionRefused(message, cause string) error {
	return projectionError(seam.CodeProtocolUnqualified, seam.PhaseValidation, seam.RetryNever, message, cause)
}

// projectionDiagnostic logs what the seam's diagnostics section requires and
// nothing more: no subject, content, keyword, vector or credential material
// ever reaches it, and the digest appears as a short prefix, never as a label.
func (s *Store) projectionDiagnostic(level, operation, database string, generation Generation, started time.Time, outcome, cause string, extra ...any) {
	if s == nil || s.log == nil {
		return
	}
	args := projectionDiagnosticArgs(operation, database, generation, started, outcome, cause, extra...)
	switch level {
	case "warn":
		s.log.Warn("palace projection source", args...)
	case "debug":
		s.log.Debug("palace projection source", args...)
	default:
		s.log.Info("palace projection source", args...)
	}
}

func projectionDiagnosticArgs(operation, database string, generation Generation, started time.Time, outcome, cause string, extra ...any) []any {
	args := []any{"module", "palace", "operation", operation, "database", database,
		"generation_sequence", generation.Sequence, "generation_digest", projectionDigestPrefix(generation.Digest),
		"graph_revision", generation.GraphRevision, "duration_ms", time.Since(started).Milliseconds(),
		"outcome", outcome, "cause", cause}
	return append(args, extra...)
}

// slowProjectionAcquire is how long an acquire takes before it is news even when nothing changed.
const slowProjectionAcquire = 250 * time.Millisecond

// acquireNewsLocked says why acquiring database at generation is news: its first acquire since the Store opened, or
// a generation other than the one it was last acquired at (its content changed). The same generation acquired again
// is steady state and says "": host agent presence re-reads the agents database at every lease renewal (10 s) and
// page reads resolve agents about once a second, which logged this line at INFO 542 times in 10 minutes on 0.1.551.
func (s *Store) acquireNewsLocked(database string, generation Generation) string {
	if s.acquired == nil {
		s.acquired = make(map[string]Generation)
	}
	last, seen := s.acquired[database]
	s.acquired[database] = generation
	switch {
	case !seen:
		return "first_acquire"
	case last != generation:
		return "generation_changed"
	}
	return ""
}

// acquireLevel logs a news acquire, or a slow one, at INFO and a steady-state repeat at DEBUG (--debug=palace).
func acquireLevel(news string, started time.Time) (level, because string) {
	switch {
	case news != "":
		return "info", news
	case time.Since(started) >= slowProjectionAcquire:
		return "info", "slow"
	}
	return "debug", "same_generation"
}

func projectionDigestPrefix(digest string) string {
	if len(digest) <= 12 {
		return digest
	}
	return digest[:12]
}
