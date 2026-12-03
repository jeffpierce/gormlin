package palace

// similarity_publish_file.go — publishSimilarity, moved unchanged from
// similarity_projection_build.go when the in-memory state got its own publish
// (publishMaintained). It serves the temporary-file backing above the
// in-memory bound, whose coverage is captured against the held View here.

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// publishSimilarity captures coverage against the held View, re-reads every
// input, and swaps the state in only if nothing moved underneath. file is the
// temporary backing of built, if any; it is closed when publication fails.
func (p *SimilarityProjection) publishSimilarity(ctx context.Context, gate *similarityRebuildGate, view View, built *similarityBuilt,
	file *similarityFileState, policy SimilarityPolicy, revision uint64, cohort VectorCohort, coverageOwner *IndexCoverage, started time.Time) error {
	database, generation := view.Database(), view.Generation()
	published := false
	defer func() {
		if !published {
			p.closeSimilarityFile(file)
		}
	}()
	var coverage *seam.PalaceScopedIndexCoverageReply
	if coverageOwner != nil {
		releaseMemory, reserveErr := tryReserveSimilarityMemory(ctx, similarityWorkingReserve)
		if reserveErr != nil {
			return reserveErr
		}
		var err error
		if file != nil {
			err = similarityWriteCapturedCoverage(ctx, coverageOwner, view, cohort, revision, file.session.dir)
			file.hasCoverage = err == nil
		} else {
			coverage, err = similarityCaptureCoverage(ctx, coverageOwner, view, cohort, revision)
		}
		releaseMemory()
		if err != nil {
			return err
		}
	}
	if err := memoryContext(ctx); err != nil {
		return err
	}
	currentPolicy, currentRevision, err := p.resolvePolicy(ctx)
	if err != nil {
		return err
	}
	currentCohort, err := p.resolveCohort(ctx)
	if err != nil {
		return err
	}
	if currentPolicy != policy || currentRevision != revision || currentCohort != cohort {
		return similarityRebuildStale()
	}
	if err := p.checkGeneration(ctx, database, generation); err != nil {
		return err
	}
	built.generation, built.builtUnder = generation, BuiltUnder{Cohort: cohort, ConfigRevision: revision}
	built.policy, built.state, built.coverage = policy, ProjectionReady, coverage
	if built.builtAt.IsZero() {
		built.builtAt = time.Now().UTC()
	}
	p.mu.Lock()
	if p.closed || gate.discarded || p.epochs[database] != gate.epoch || ctx.Err() != nil {
		p.mu.Unlock()
		if err := ctx.Err(); err != nil {
			return err
		}
		return similarityRebuildStale()
	}
	p.nextIdentity++
	built.identity = p.nextIdentity
	retired := p.retireSimilarityLocked(p.built[database])
	if p.built == nil {
		p.built = make(map[string]*similarityBuilt)
	}
	p.built[database] = built
	p.mu.Unlock()
	published = true
	p.closeSimilarityFile(retired)
	return nil
}
