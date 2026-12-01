package palace

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A selection contains no retained projection slices. Its identity allows the
// read to verify that no concurrent rebuild or discard replaced its answer.
type similaritySelection struct {
	identity uint64
	stamp    similarityReadStamp
	onDemand bool
}

func (p *SimilarityProjection) selectBuilt(database string) (similaritySelection, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	b := p.built[database]
	if b == nil {
		return similaritySelection{}, false
	}
	return similaritySelection{identity: b.identity, onDemand: b.onDemand,
		stamp: similarityReadStamp{generation: b.generation, state: b.state, builtUnder: b.builtUnder,
			policy: b.policy, builtAt: b.builtAt, rebuildMS: b.rebuildMillis,
			entries: b.entries, approxBytes: b.approxBytes}}, true
}

func (p *SimilarityProjection) invalidateSelected(database string, id uint64) {
	p.mu.Lock()
	var file *similarityFileState
	if b := p.built[database]; b != nil && b.identity == id {
		p.invalidateSimilarityEpochLocked(database)
		if gate := p.gates[database]; gate != nil {
			gate.discarded = true
		}
		delete(p.built, database)
		p.compactSimilarityBuiltLocked()
		file = p.retireSimilarityLocked(b)
	}
	p.mu.Unlock()
	p.closeSimilarityFile(file)
}

func (p *SimilarityProjection) markSelectedStale(database string, id uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if b := p.built[database]; b != nil && b.identity == id {
		b.state = ProjectionStale
	}
}

func (p *SimilarityProjection) markSelectedReady(database string, id uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if b := p.built[database]; b != nil && b.identity == id {
		b.state = ProjectionReady
	}
}

func similarityIsStale(err error) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.UnderlyingCause.Type == CauseProjectionStale
}

// selectForRead resolves live inputs without holding the projection mutex.
// A changed authority invalidates only the exact state that was inspected.
func (s *SimilarityService) selectForRead(ctx context.Context, database string, freshness seam.PalaceSimilarityFreshness) (similaritySelection, bool, error) {
	if s.store == nil || s.projection == nil {
		return similaritySelection{}, false, projectionUnavailable("The Palace similarity service has no store.", CauseProjectionUnavailable)
	}
	for {
		if err := memoryContext(ctx); err != nil {
			return similaritySelection{}, false, err
		}
		policy, revision, err := s.projection.resolvePolicy(ctx)
		if err != nil {
			return similaritySelection{}, false, err
		}
		cohort, err := s.projection.resolveCohort(ctx)
		if err != nil {
			return similaritySelection{}, false, err
		}
		current, err := s.store.CurrentGeneration(ctx, database)
		if err != nil {
			return similaritySelection{}, false, err
		}
		selected, ok := s.projection.selectBuilt(database)
		// Only a change of the policy VALUES or the cohort discards the state
		// (a full rebuild). A configuration revision that moved for any other
		// field is staleness: the next current read restamps it incrementally.
		if ok && (selected.stamp.policy != policy || selected.stamp.builtUnder.Cohort != cohort) {
			s.projection.invalidateSelected(database, selected.identity)
			continue
		}
		stale := !ok || selected.stamp.generation.Database != current.Database || selected.stamp.generation.Digest != current.Digest ||
			selected.stamp.builtUnder.ConfigRevision != revision
		if ok && stale {
			s.projection.markSelectedStale(database, selected.identity)
			selected.stamp.state = ProjectionStale
		} else if ok && selected.stamp.state == ProjectionStale {
			s.projection.markSelectedReady(database, selected.identity)
			selected.stamp.state = ProjectionReady
		}
		if freshness != seam.PalaceSimilarityFreshnessCurrent || !stale {
			return selected, ok, nil
		}
		view, err := s.store.AcquireView(ctx, database)
		if err != nil {
			return similaritySelection{}, false, err
		}
		err = s.projection.rebuildHeld(ctx, view, true)
		view.Release()
		if similarityIsStale(err) {
			continue
		}
		if err != nil {
			return similaritySelection{}, false, err
		}
	}
}

func (p *SimilarityProjection) readSelected(ctx context.Context, database string, selected similaritySelection, source int64, opts SimilarityQueryOptions) ([]SimilarityRecord, SimilarityStats, *seam.PalaceScopedIndexCoverageReply, func(), bool, error) {
	noop := func() {}
	p.mu.Lock()
	b := p.built[database]
	if b == nil || b.identity != selected.identity {
		p.mu.Unlock()
		return nil, SimilarityStats{}, nil, noop, false, nil
	}
	stats, coverage, file := b.stats, b.coverage, b.file
	if file == nil {
		opts.ReciprocalOnly = opts.ReciprocalOnly || b.policy.RequireReciprocal
		records := similarityVisibleRecords(source, b.neighbors[source], b.archived, opts)
		p.mu.Unlock()
		return records, stats, coverage, noop, true, nil
	}
	file.readers++
	p.mu.Unlock()
	if source == 0 {
		p.releaseSimilarity(file)
		return nil, stats, nil, noop, true, memoryContext(ctx)
	}
	reserve := similarityWorkingReserve
	if file.hasCoverage {
		releaseMeasure, err := tryReserveSimilarityMemory(ctx, 64<<10)
		if err != nil {
			p.releaseSimilarity(file)
			return nil, SimilarityStats{}, nil, noop, true, err
		}
		required, err := similarityCoverageRequiredBytes(ctx, file.session.dir)
		releaseMeasure()
		if err != nil {
			p.releaseSimilarity(file)
			return nil, SimilarityStats{}, nil, noop, true, err
		}
		if required > ProjectionMaxRetainedBytes-reserve {
			p.releaseSimilarity(file)
			return nil, SimilarityStats{}, nil, noop, true, projectionUnavailable("The similarity result exceeds the available working memory.", CauseProjectionBoundExceeded)
		}
		reserve += required
	}
	releaseMemory, err := tryReserveSimilarityMemory(ctx, reserve)
	if err != nil {
		p.releaseSimilarity(file)
		return nil, SimilarityStats{}, nil, noop, true, err
	}
	done := func() { releaseMemory(); p.releaseSimilarity(file) }
	records, err := file.backing.read(ctx, source, opts)
	if err != nil {
		done()
		return nil, SimilarityStats{}, nil, noop, true, err
	}
	if file.hasCoverage {
		coverage, err = similarityReadCoverage(ctx, file.session.dir, reserve-similarityWorkingReserve)
		if err != nil {
			done()
			return nil, SimilarityStats{}, nil, noop, true, err
		}
		stamp := selected.stamp
		if coverage == nil || coverage.Embedded == nil || coverage.EmbeddedArchived == nil || !coverage.CohortQualified ||
			coverage.Database != database || coverage.Generation.Sequence != stamp.generation.Sequence ||
			coverage.Generation.Digest != stamp.generation.Digest || coverage.Generation.GraphRevision != stamp.generation.GraphRevision ||
			!sameEmbeddingModel(coverage.Cohort.Model, stamp.builtUnder.Cohort.Model) || coverage.Cohort.InputScheme != stamp.builtUnder.Cohort.InputScheme ||
			coverage.Cohort.Dimensions != stamp.builtUnder.Cohort.Dimensions ||
			coverage.ConfigRevision != stamp.builtUnder.ConfigRevision || coverage.State != string(ProjectionReady) {
			done()
			return nil, SimilarityStats{}, nil, noop, true, projectionUnavailable("The saved similarity coverage is unavailable or mismatched.", CauseProjectionUnavailable)
		}
	}
	return records, stats, coverage, done, true, nil
}

// A long on-demand scan may outlive a config edit or database replacement.
// Revalidate every authority and re-read the selected state before returning.
func (s *SimilarityService) confirmSelection(ctx context.Context, database string, selected similaritySelection, freshness seam.PalaceSimilarityFreshness) (similaritySelection, bool, error) {
	policy, revision, err := s.projection.resolvePolicy(ctx)
	if err != nil {
		return similaritySelection{}, false, err
	}
	cohort, err := s.projection.resolveCohort(ctx)
	if err != nil {
		return similaritySelection{}, false, err
	}
	if policy != selected.stamp.policy || cohort != selected.stamp.builtUnder.Cohort {
		s.projection.invalidateSelected(database, selected.identity)
		return similaritySelection{}, false, nil
	}
	current, err := s.store.CurrentGeneration(ctx, database)
	if err != nil {
		return similaritySelection{}, false, err
	}
	stale := current.Database != selected.stamp.generation.Database || current.Digest != selected.stamp.generation.Digest ||
		revision != selected.stamp.builtUnder.ConfigRevision
	if stale {
		s.projection.markSelectedStale(database, selected.identity)
	}
	selectedNow, ok := s.projection.selectBuilt(database)
	if !ok || selectedNow.identity != selected.identity {
		return similaritySelection{}, false, nil
	}
	if stale && freshness == seam.PalaceSimilarityFreshnessCurrent {
		return similaritySelection{}, false, nil
	}
	return selectedNow, true, memoryContext(ctx)
}
