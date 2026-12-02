package palace

// similarity_coverage_lazy.go — Gormlin-native. The coverage counts a
// neighbors reply carries are captured on the first read of a published
// in-memory state, against a View of that state's own generation, and kept on
// the state. The write hook and the background build never compute coverage
// (it is a whole-database count, not similarity work): a write that changed no
// vector must cost no O(n) pass (gormlin_bugs:580). When the state is behind
// the Store, no count is attached and the composition's coverage decorator
// joins its own read by stamp, as it always has.

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (p *SimilarityProjection) coverageAt(ctx context.Context, database string, selected similaritySelection) *seam.PalaceScopedIndexCoverageReply {
	p.mu.Lock()
	owner, b := p.coverage, p.built[database]
	if owner == nil || b == nil || b.identity != selected.identity || b.file != nil || p.store == nil {
		p.mu.Unlock()
		return nil
	}
	if b.coverage != nil {
		coverage := b.coverage
		p.mu.Unlock()
		return coverage
	}
	generation, cohort, revision := b.generation, b.builtUnder.Cohort, b.builtUnder.ConfigRevision
	p.mu.Unlock()
	started := time.Now()
	view, err := p.store.AcquireView(ctx, database)
	if err != nil {
		return nil
	}
	defer view.Release()
	if view.Generation().Digest != generation.Digest {
		return nil
	}
	coverage, err := similarityCaptureCoverage(ctx, owner, view, cohort, revision)
	if err != nil || coverage == nil {
		if err != nil {
			p.diagnostic("debug", "coverage_capture", database, generation, started, "skipped", similarityErrorCause(err),
				"effect", "the reply carries no coverage counts; the coverage decorator reads them itself")
		}
		return nil
	}
	p.mu.Lock()
	if current := p.built[database]; current != nil && current.identity == selected.identity {
		current.coverage = coverage
	}
	p.mu.Unlock()
	return coverage
}
