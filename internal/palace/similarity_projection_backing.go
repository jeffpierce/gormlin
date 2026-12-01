package palace

import (
	"context"
	"errors"
	"fmt"
)

// Build a private, generation-owned backing. No View data is kept after the
// caller releases the View; only derived postings are written.
func (p *SimilarityProjection) buildSimilarityFile(ctx context.Context, view View, cohort VectorCohort, policy SimilarityPolicy) (*similarityFileState, SimilarityStats, int, int, error) {
	reserve := similarityWorkingReserve
	if policy.TopK > 0 {
		// Top-K candidates, margins, archive flags and row slices coexist.
		// The configured Top-K is normally <=100; guard arithmetic for
		// injected policy readers without silently reducing their selection.
		if int64(policy.TopK) > (ProjectionMaxRetainedBytes-reserve)/1024 {
			return nil, SimilarityStats{}, 0, 0, projectionUnavailable("The similarity working set exceeds the available memory.", CauseProjectionBoundExceeded)
		}
		reserve += int64(policy.TopK) * 1024
	}
	gen := view.Generation()
	retained := int64(8192) + 4*int64(len(p.store.dir)) + int64(len(gen.Database)) + int64(len(gen.Digest)) + int64(len(cohort.Model)) + int64(len(cohort.InputScheme)) + int64(len(cohort.ModelDigest))
	if retained < 0 || retained > ProjectionMaxRetainedBytes-reserve {
		return nil, SimilarityStats{}, 0, 0, projectionUnavailable("The similarity working set exceeds the available memory.", CauseProjectionBoundExceeded)
	}
	releaseMemory, err := tryReserveSimilarityMemory(ctx, reserve+retained)
	if err != nil {
		return nil, SimilarityStats{}, 0, 0, err
	}
	transferred := false
	defer func() {
		if !transferred {
			releaseMemory()
		}
	}()
	session, err := similarityNewTempSession(ctx, p.store.dir, p.log)
	if err != nil {
		return nil, SimilarityStats{}, 0, 0, fmt.Errorf("similarity temporary session: %w", err)
	}
	backing, err := similarityCreateBackingIn(ctx, session.dir)
	if err != nil {
		return nil, SimilarityStats{}, 0, 0, errors.Join(err, session.Close())
	}
	file := &similarityFileState{backing: backing, session: session}
	complete := false
	defer func() {
		if !complete {
			p.closeSimilarityFile(file)
		}
	}()
	excluded, err := similarityAuthorityExcluded(ctx, view)
	if err != nil {
		return nil, SimilarityStats{}, 0, 0, err
	}
	var scanErr error
	count := 0
	err = view.EachVector(ctx, cohort, func(id int64, _ []float32, sourceArchived bool) bool {
		count++
		if scanErr = memoryContext(ctx); scanErr != nil {
			return false
		}
		if policy.TopK <= 0 {
			scanErr = backing.append(ctx, id, sourceArchived, nil, nil)
			return scanErr == nil
		}
		var records []SimilarityRecord
		var archived map[int64]bool
		records, archived, scanErr = similarityScanShaped(ctx, view, cohort, policy, id, excluded)
		if scanErr != nil {
			return false
		}
		scanErr = backing.append(ctx, id, sourceArchived, records, archived)
		return scanErr == nil
	})
	if err != nil {
		return nil, SimilarityStats{}, 0, 0, err
	}
	if scanErr != nil {
		return nil, SimilarityStats{}, 0, 0, scanErr
	}
	stats, entries, err := backing.finalize(ctx, policy)
	if err != nil {
		return nil, SimilarityStats{}, 0, 0, err
	}
	complete = true
	file.retainedBytes = retained
	similarityMemory.Release(reserve)
	transferred = true
	return file, stats, entries, count, nil
}
