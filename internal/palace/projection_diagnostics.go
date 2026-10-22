package palace

// projection_diagnostics.go — the typed errors and the one diagnostic the
// projection seam emits.
//
// W-native file, written by the Store owner. The failure vocabulary is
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
// CauseType here covers every stage ruling 72 names.
//
// CauseType and UnderlyingCause.Type are DISTINCT fields
// (internal/seam/errors.go:139-147): the second is this stage's own token and is
// what the diagnostics log, the first is the closed wire classification
// wire-contract.v1.md asks the producer to supply. Ruling 72 leaves no boundary to
// compose it. projection_error_cause.go holds the table.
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
	args := []any{"module", "palace", "operation", operation, "database", database,
		"generation_sequence", generation.Sequence, "generation_digest", projectionDigestPrefix(generation.Digest),
		"graph_revision", generation.GraphRevision, "duration_ms", time.Since(started).Milliseconds(),
		"outcome", outcome, "cause", cause}
	args = append(args, extra...)
	if level == "warn" {
		s.log.Warn("palace projection source", args...)
		return
	}
	s.log.Info("palace projection source", args...)
}

func projectionDigestPrefix(digest string) string {
	if len(digest) <= 12 {
		return digest
	}
	return digest[:12]
}
