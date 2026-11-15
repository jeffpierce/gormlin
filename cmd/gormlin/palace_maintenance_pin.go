package main

import (
	"context"
	"errors"

	palacestore "github.com/jeffpierce/gormlin/internal/palace"
)

// maintenanceCoveragePin resolves the same live pin as coverage reads, once for
// the audit's held View. It does not run an embedder or perform network calls.
func (r *indexCoverageReader) maintenanceCoveragePin(ctx context.Context) (palacestore.VectorCohort, uint64, error) {
	if r.pin == nil {
		return palacestore.VectorCohort{}, 0, errors.New("live coverage configuration is unavailable")
	}
	model, revision, err := r.pin(ctx)
	if err != nil {
		return palacestore.VectorCohort{}, 0, err
	}
	cohort, err := r.resolveCoveragePin(ctx, model, revision)
	if err != nil {
		return palacestore.VectorCohort{}, 0, err
	}
	r.notePinRecovery()
	return cohort, revision, nil
}
