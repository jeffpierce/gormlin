package main

import (
	"context"
	"errors"
	"log/slog"

	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func coveragePinMatches(reply seam.PalaceIndexCoverageReply, cohort palacestore.VectorCohort, revision uint64) bool {
	return reply.ConfigRevision == revision && reply.Cohort.Model == cohort.Model &&
		reply.Cohort.InputScheme == cohort.InputScheme && reply.Cohort.ModelDigest == cohort.ModelDigest &&
		reply.Cohort.Dimensions == cohort.Dimensions && reply.State != "empty"
}

// resolveCoveragePin holds only the reader-owned admission token during the
// network-free Store read, publication and receipt. PinnedCohortFromStore has
// released the Store lock before SetPinnedCohort acquires the projection lock.
func (r *indexCoverageReader) resolveCoveragePin(ctx context.Context, model string, revision uint64) (palacestore.VectorCohort, error) {
	r.pinResolveOnce.Do(func() { r.pinResolve = make(chan struct{}, 1) })
	select {
	case r.pinResolve <- struct{}{}:
	case <-ctx.Done():
		return palacestore.VectorCohort{}, ctx.Err()
	}
	defer func() { <-r.pinResolve }()
	if err := ctx.Err(); err != nil {
		return palacestore.VectorCohort{}, err
	}
	cohort, source := pinnedCohort(r.store, model)
	if err := ctx.Err(); err != nil {
		return palacestore.VectorCohort{}, err
	}
	r.projection.SetPinnedCohort(cohort, revision)
	r.notePin(cohort, source, revision)
	return cohort, nil
}

// readWithPinFailure never relabels an old pin as current. A stamped read
// remains available as historical data, explicitly marked unverified.
func (r *indexCoverageReader) readWithPinFailure(ctx context.Context, query seam.PalaceIndexCoverageQuery, cause error) (seam.PalaceIndexCoverageReply, error) {
	if err := ctx.Err(); err != nil {
		return seam.PalaceIndexCoverageReply{}, err
	}
	if errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded) {
		return seam.PalaceIndexCoverageReply{}, cause
	}
	if query.Freshness != "" && query.Freshness != "stamped" && query.Freshness != "current" {
		return r.projection.Read(ctx, r.store, query)
	}
	classification := coveragePinCause(cause)
	r.notePinFailure(classification)
	if query.Freshness == "current" {
		return seam.PalaceIndexCoverageReply{}, seam.TypedError{
			Code: seam.CodeRouteUnavailable, Phase: seam.PhaseRouting, Retryability: seam.RetryExplicitPolicyOnly,
			Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
			Message:   "Current index coverage is unavailable because embedding settings could not be read.",
			CauseType: seam.RefusalDependencyUnavailable,
			UnderlyingCause: seam.UnderlyingCause{Source: "config", Type: "coverage_pin_read_failed",
				Reason: "coverage_pin_read_failed", Message: "The live embedding configuration could not be read.", CauseChain: []string{classification}},
		}
	}
	reply, err := r.projection.Read(ctx, r.store, query)
	if err == nil {
		reply.PinStatus, reply.PinCause = "unverified", classification
	}
	return reply, err
}

// A typed error's code and reason are closed classifications; arbitrary
// configuration content and error strings must not enter a diagnostic.
func coveragePinCause(err error) string {
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.Code != "" {
		code := safeCoverageCause(string(typed.Code))
		if code != "" {
			if reason := safeCoverageCause(typed.UnderlyingCause.Reason); reason != "" {
				return code + ":" + reason
			}
			return code
		}
	}
	return "configuration_read_failed"
}

func safeCoverageCause(value string) string {
	if len(value) == 0 || len(value) > 80 {
		return ""
	}
	for _, c := range value {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return ""
		}
	}
	return value
}

func (r *indexCoverageReader) notePinFailure(cause string) {
	r.mu.Lock()
	changed := r.pinFailure != cause
	r.pinFailure = cause
	r.mu.Unlock()
	if changed {
		r.coveragePinLog().Warn("palace coverage pin unavailable", "module", string(seam.ModulePalaceIndexCoverage),
			"operation", "coverage_pin_read", "cause", cause, "effect", "current reads unavailable; stamped reads unverified")
	}
}

func (r *indexCoverageReader) notePinRecovery() {
	r.mu.Lock()
	previous := r.pinFailure
	r.pinFailure = ""
	r.mu.Unlock()
	if previous != "" {
		r.coveragePinLog().Info("palace coverage pin recovered", "module", string(seam.ModulePalaceIndexCoverage),
			"operation", "coverage_pin_read", "previous_cause", previous)
	}
}

func (r *indexCoverageReader) coveragePinLog() *slog.Logger {
	if r.log != nil {
		return r.log
	}
	return slog.Default()
}
