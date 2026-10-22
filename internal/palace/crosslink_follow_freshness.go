package palace

// crosslink_follow_freshness.go — the freshness check, the published-state read
// and the diagnostics for crosslink's SetProjection. Split from
// crosslink_follow_projection.go at a function boundary for CLAUDE.md's 300-line
// bound; that file's header governs this one.

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ensureCurrent is follow's freshness requirement: cached state for exactly this
// scope, whose member Generations AND whose crosslink revision still match what
// the store reports right now. Anything else acquires a fresh ViewSet and
// rebuilds before the caller reads, inside this one call, so the reply is shaped
// from what was just published (ruling 1).
func (p *crosslinkFollowProjection) ensureCurrent(ctx context.Context, scope []string) (crosslinkRequestView, error) {
	cached := p.snapshot()
	fresh, err := p.freshView(ctx, cached, scope)
	if err != nil {
		return crosslinkRequestView{}, err
	}
	if fresh {
		return cached, nil
	}
	views, err := p.source.AcquireViews(ctx, scope)
	if err != nil {
		return crosslinkRequestView{}, err
	}
	defer views.Release()
	return p.buildSet(ctx, views)
}

// snapshot returns the published build, its Generations and its scope. Each
// RebuildSet publishes a freshly built value, so a caller may read what it was
// handed even if a later rebuild replaces the field underneath it.
func (p *crosslinkFollowProjection) snapshot() crosslinkRequestView {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return crosslinkRequestView{build: p.built, generations: append([]Generation(nil), p.generations...), scope: append([]string(nil), p.scope...)}
}

func (p *crosslinkFollowProjection) freshView(ctx context.Context, view crosslinkRequestView, scope []string) (bool, error) {
	if len(view.scope) == 0 || !sameScope(view.scope, scope) {
		return false, nil
	}
	currentRevision, err := p.rows.CrosslinkRevision(ctx)
	if err != nil {
		return false, err
	}
	if currentRevision != view.build.revision {
		return false, nil
	}
	byDatabase := make(map[string]Generation, len(view.generations))
	for _, g := range view.generations {
		byDatabase[g.Database] = g
	}
	for _, name := range scope {
		live, err := p.source.CurrentGeneration(ctx, name)
		if err != nil {
			return false, err
		}
		cached, ok := byDatabase[name]
		if !ok || cached.Digest != live.Digest {
			return false, nil
		}
	}
	return true, nil
}

// fresh is kept as a state-inspection helper for projection diagnostics/tests.
func (p *crosslinkFollowProjection) fresh(ctx context.Context, scope []string) (bool, error) {
	return p.freshView(ctx, p.snapshot(), scope)
}

// crosslinkFootprintBytes is this projection's own rough accounting of what it
// holds, never a snapshot measurement.
func crosslinkFootprintBytes(rows []CrossDBEdge, endpoints map[crosslinkEndpointKey]crosslinkEndpointFact) int {
	total := 0
	for _, row := range rows {
		total += len(row.SourceDB) + len(row.TargetDB) + len(row.RelationType) + len(row.CreatedBy) + 64
	}
	for key, fact := range endpoints {
		total += len(key.database) + len(fact.subject) + len(fact.updatedAt) + 24
	}
	return total
}

// diagnostic logs module palace.crosslink, operation projection_rebuild, with the
// requested scope, every member Generation and the crosslink revision the rows
// were read at, so a rebuild is traceable through `gormlin --debug=palace.crosslink`
// with no source edit.
func (p *crosslinkFollowProjection) diagnostic(level string, scope []string, generations []Generation,
	revision uint64, started time.Time, outcome, cause string, extra ...any,
) {
	if p == nil || p.log == nil {
		return
	}
	args := []any{"module", string(seam.ModulePalaceCrosslink), "operation", "projection_rebuild",
		"projection", crosslinkProjectionName, "scope", scope, "crosslink_revision", revision,
		"duration_ms", time.Since(started).Milliseconds(), "outcome", outcome, "cause", cause}
	for _, generation := range generations {
		args = append(args, "generation_"+generation.Database+"_sequence", generation.Sequence,
			"generation_"+generation.Database+"_digest", projectionDigestPrefix(generation.Digest))
	}
	args = append(args, extra...)
	if level == "warn" {
		p.log.Warn("palace crosslink projection", args...)
		return
	}
	p.log.Info("palace crosslink projection", args...)
}
