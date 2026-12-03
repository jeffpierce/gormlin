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

// selectForRead resolves live inputs without holding the projection mutex.
// It never runs a full build on the caller's path: with no usable state it
// starts (or joins) the background build, waits at most similarityReadWait,
// and otherwise returns the typed degraded state (similarity_async.go). rounds is
// the read's budget, shared with the caller's loop: a burst must not stall it (bugs:561).
func (s *SimilarityService) selectForRead(ctx context.Context, database string, freshness seam.PalaceSimilarityFreshness, reader string, rounds *similarityReadRounds) (similaritySelection, bool, *seam.PalaceSimilarityDegradation, error) {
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
			// RULING 4 (contracts/catalog/palace-similarity.v1.md): policy VALUES and
			// the cohort decide what a stamped read serves; a config revision bump
			// alone does not. Under values other than the state's it answers empty,
			// never serving numbers as true of a policy they were not computed under,
			// and repairs nothing: the state is kept, so the next current read or write
			// hook re-derives it without scoring a pair. If the values revert (A -> B
			// -> A) the kept state serves again, answered stale (older config revision).
			s.projection.diagnostic("debug", "projection_read", database, selected.stamp.generation, time.Now(), "stamped_empty", "policy_changed",
				"reader", reader, "config_revision", revision, "built_revision", selected.stamp.builtUnder.ConfigRevision)
			ok = false
		} else if changed && rounds.spent() {
			ok, cause = false, "stale_rounds" // the burst keeps superseding the re-derive; the old state is under other values: no build runs on this read (below)
		} else if changed {
			rounds.n++
			if failed := s.projection.retainedFailure(ctx, database); failed != nil { // inside its backoff: no walk
				return similaritySelection{}, false, s.projection.failedRead(failed, reader, "none"), nil
			}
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
			if rounds.seen = append(rounds.seen, projectionDigestPrefix(current.Digest)); rounds.spent() { // every build waited for above spent a round (bugs:561)
				return similaritySelection{}, false, s.projection.unansweredRead(database, reader, "the budget is spent and no policy-compatible state can answer; no build is started on this read", selected.stamp.generation, nil, rounds), nil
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
			rounds.n++ // the read goes around again: that spends from the one budget too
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
		if failed := s.projection.retainedFailure(ctx, database); failed != nil { // inside its backoff: no walk, no receipt
			return selected, true, s.projection.failedRead(failed, reader, "previous_state"), nil
		}
		if rounds.seen = append(rounds.seen, projectionDigestPrefix(current.Digest)); rounds.spent() {
			return selected, true, s.projection.staleBoundRead(database, reader, selected.stamp.generation, rounds, "previous_state",
				"writes kept landing during the catch-up; the last published state answers, stale"), nil
		}
		rounds.n++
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
	if !ok {
		return similaritySelection{}, false, nil
	} else if selectedNow.identity != selected.identity { // replaced: what was read is older; the caller may answer it stale at its bound
		selected.stamp.state = ProjectionStale
		return selected, false, nil
	}
	// This answer's own state, from its own comparison as in selectForRead; the
	// published state is not written, so it may still say stale.
	if stale {
		selectedNow.stamp.state = ProjectionStale
	} else if selectedNow.stamp.state == ProjectionStale {
		selectedNow.stamp.state = ProjectionReady
	}
	if stale && freshness == seam.PalaceSimilarityFreshnessCurrent {
		return selectedNow, false, nil // not current, but the caller may answer it stale at its bound (bugs:561)
	}
	return selectedNow, true, memoryContext(ctx)
}
