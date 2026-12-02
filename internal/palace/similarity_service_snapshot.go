package palace

import (
	"context"
	"errors"
	"time"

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

// failedRead is the typed degraded answer of a read while database's last
// build failed and its retry is not due (similarity_async_retain.go). The wire
// has one mode; phase "failed" and the typed cause tell it from a running build.
// A read logs this at DEBUG only: the ERROR belongs to the failed build.
func (p *SimilarityProjection) failedRead(f *similarityFailure, reader, answer string) *seam.PalaceSimilarityDegradation {
	p.diagnostic("debug", "failed_read", f.database, f.generation, f.at, "degraded", f.cause, "operation_id", f.operationID, "reader", reader,
		"attempt", f.attempt, "retry_after_ms", time.Until(f.retryAt).Milliseconds(), "answer", answer, "error", f.err)
	return &seam.PalaceSimilarityDegradation{Mode: seam.PalaceSimilarityDegradationBuilding, Cause: f.cause, Phase: similarityPhaseFailed,
		OperationID: f.operationID, ElapsedMS: time.Since(f.at).Milliseconds(), Answer: answer}
}

func similarityIsStale(err error) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.UnderlyingCause.Type == CauseProjectionStale
}

// selectForRead resolves live inputs without holding the projection mutex.
// It never runs a full build on the caller's path: with no usable state it
// starts (or joins) the background build, waits at most similarityReadWait,
// and otherwise returns the typed degraded state (similarity_async.go).
func (s *SimilarityService) selectForRead(ctx context.Context, database string, freshness seam.PalaceSimilarityFreshness, reader string) (similaritySelection, bool, *seam.PalaceSimilarityDegradation, error) {
	if s.store == nil || s.projection == nil {
		return similaritySelection{}, false, nil, projectionUnavailable("The Palace similarity service has no store.", CauseProjectionUnavailable)
	}
	cause := "not_built"
	for attempt := 0; ; attempt++ {
		if err := memoryContext(ctx); err != nil {
			return similaritySelection{}, false, nil, err
		}
		policy, revision, err := s.projection.resolvePolicy(ctx)
		if err != nil {
			return similaritySelection{}, false, nil, err
		}
		cohort, err := s.projection.resolveCohort(ctx)
		if err != nil {
			return similaritySelection{}, false, nil, err
		}
		current, err := s.store.CurrentGeneration(ctx, database)
		if err != nil {
			return similaritySelection{}, false, nil, err
		}
		selected, ok := s.projection.selectBuilt(database)
		// A change of the policy VALUES or the cohort: a narrower policy is
		// re-derived from the raw lists in place; anything else retires the
		// state and builds in the background.
		changed := ok && (selected.stamp.policy != policy || selected.stamp.builtUnder.Cohort != cohort)
		if changed && freshness != seam.PalaceSimilarityFreshnessCurrent {
			// RULING 4 (contracts/catalog/palace-similarity.v1.md): a stamped read
			// never serves, nor repairs, a state built under a policy that is no
			// longer configured: it answers empty. The state is kept, so the next
			// current read or write hook re-derives it without scoring a pair.
			s.projection.diagnostic("debug", "projection_read", database, selected.stamp.generation, time.Now(), "stamped_empty", "policy_changed",
				"reader", reader, "config_revision", revision, "built_revision", selected.stamp.builtUnder.ConfigRevision)
			ok = false
		} else if changed {
			err := s.projection.catchUpNow(ctx, database)
			need, needed := similarityNeedsBuild(err)
			switch {
			case err == nil || similarityIsStale(err):
				continue
			case !needed:
				return similaritySelection{}, false, nil, err
			}
			s.projection.invalidateSelected(database, selected.identity)
			s.projection.noteRetired(database, need)
			ok, cause = false, need
		}
		if !ok {
			// Stamped answers from what is built (empty: nothing) and starts
			// nothing; it names a build that is already running.
			if freshness != seam.PalaceSimilarityFreshnessCurrent {
				if job := s.projection.jobFor(database); job != nil {
					return similaritySelection{}, false, s.projection.degradedRead(job, reader, "none"), nil
				}
				return similaritySelection{}, false, nil, nil
			}
			job, failed := s.projection.startOrJoin(ctx, database, cause)
			if failed != nil { // a retained failure inside its backoff: answer at once, no retry loop
				return similaritySelection{}, false, s.projection.failedRead(failed, reader, "none"), nil
			}
			if job == nil {
				return similaritySelection{}, false, nil, projectionUnavailable("The Palace similarity projection is closed.", CauseProjectionUnavailable)
			}
			if !job.wait(ctx, similarityReadWait) {
				return similaritySelection{}, false, s.projection.degradedRead(job, reader, "none"), memoryContext(ctx)
			}
			if job.err != nil && (attempt >= 2 || !(errors.Is(job.err, context.Canceled) || similarityIsStale(job.err))) {
				return similaritySelection{}, false, nil, similarityBuildFailed(job)
			}
			continue
		}
		stale := !ok || selected.stamp.generation.Database != current.Database || selected.stamp.generation.Digest != current.Digest ||
			selected.stamp.builtUnder.ConfigRevision != revision
		// Staleness belongs to this answer, never to the published state: a
		// read writes no field of it (a restamp copies it concurrently).
		if ok && stale {
			selected.stamp.state = ProjectionStale
		} else if ok && selected.stamp.state == ProjectionStale {
			selected.stamp.state = ProjectionReady
		}
		if job := s.projection.jobFor(database); job != nil && stale {
			// A full build (bulk change) is running: the earlier state answers.
			selected.stamp.state = ProjectionRebuilding
			return selected, true, s.projection.degradedRead(job, reader, "previous_state"), nil
		}
		if freshness != seam.PalaceSimilarityFreshnessCurrent || !stale {
			return selected, ok, nil, nil
		}
		err = s.projection.catchUpNow(ctx, database)
		if need, needed := similarityNeedsBuild(err); needed {
			job, failed := s.projection.startOrJoin(ctx, database, need)
			switch {
			case failed != nil: // the earlier state answers, stale, with the failure cause
				return selected, true, s.projection.failedRead(failed, reader, "previous_state"), nil
			case job == nil:
				return similaritySelection{}, false, nil, projectionUnavailable("The Palace similarity projection is closed.", CauseProjectionUnavailable)
			case !job.wait(ctx, similarityReadWait):
				selected.stamp.state = ProjectionRebuilding
				return selected, true, s.projection.degradedRead(job, reader, "previous_state"), nil
			}
			continue
		}
		if err != nil && !similarityIsStale(err) {
			return similaritySelection{}, false, nil, err
		}
	}
}

// catchUpNow brings database's state to its current View on the caller's path:
// a restamp, a re-derivation or a few rows, never a full build.
func (p *SimilarityProjection) catchUpNow(ctx context.Context, database string) error {
	view, err := p.store.AcquireView(ctx, database)
	if err != nil {
		return err
	}
	defer view.Release()
	return p.rebuildHeld(ctx, view, true)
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
	selectedNow, ok := s.projection.selectBuilt(database)
	if !ok || selectedNow.identity != selected.identity {
		return similaritySelection{}, false, nil
	}
	// This answer's own state, from its own comparison as in selectForRead; the
	// published state is not written, so it may still say stale.
	if stale {
		selectedNow.stamp.state = ProjectionStale
	} else if selectedNow.stamp.state == ProjectionStale {
		selectedNow.stamp.state = ProjectionReady
	}
	if stale && freshness == seam.PalaceSimilarityFreshnessCurrent {
		return similaritySelection{}, false, nil
	}
	return selectedNow, true, memoryContext(ctx)
}
