// ported from gormlin-app internal/palace/dbmanager_citations.go @ db473fe6225d9a91db429be4e9971df576db17d7
//
// Only the pure helpers port from the quarry file: citationTargets is
// superseded by the inline resolved+dangling append in citation_rebuild.go,
// and its known-database vocabulary builder is superseded by
// ProjectionSource.DatabaseNames (ruling 2). Everything else in the quarry
// file is deleted rather than adapted, because it is hook-driven or
// byte-writing and this seam admits neither: MemoryWritten, MemoryDeleted,
// MemoryArchived, reconcileCitationDelta, the delta memo (LastCitationDelta,
// rememberCitationDelta/forgetCitationDelta/cloneCitationDelta),
// citationRevision, citationExists, registerEngine and
// rebuildEngineCitationsLocked.
//
// citationProjection itself, and EnsureCitationProjectionLoaded's replacement,
// are W-native: this is the seam's SetProjection implementation
// (contracts/catalog/palace-projection-seam.v1.md, ruling 3) — RebuildSet,
// StampSet, Footprint, Discard, plus ensureCurrent, the stale-then-rebuild
// path a query takes before it answers. citation_service.go, split off at
// this file's function boundary for CLAUDE.md's 300-line rule, holds the
// seam.PalaceCitationsService adapter and the four query actions.
package palace

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// citationProjection is the citations SetProjection. It holds at most one
// built result at a time, for the scope it was last built against: a scope
// change replaces the cached build rather than keeping one per scope, which
// is this port's v1 simplification of "one built Generation plus one
// in-flight rebuild per database" for a set-scoped projection.
type citationProjection struct {
	source ProjectionSource
	log    *slog.Logger

	mu            sync.RWMutex
	scope         []string
	vocabulary    []string
	generations   []Generation
	state         ProjectionState
	built         citationRebuildResult
	builtAt       time.Time
	rebuildMillis int64
}

var _ SetProjection = (*citationProjection)(nil)

// newCitationProjection returns an empty (ProjectionEmpty) projection reading
// from source. log may be nil, in which case diagnostics are silently
// dropped.
func newCitationProjection(source ProjectionSource, log *slog.Logger) *citationProjection {
	return &citationProjection{source: source, log: log, state: ProjectionEmpty}
}

func (p *citationProjection) ProjectionName() string { return citationsProjectionName }

// RebuildSet reads views (already acquired by the caller) and publishes the
// derived state stamped with every member's Generation. It never writes to
// the Store and never calls another projection's Rebuild.
type citationRequestView struct {
	result      citationRebuildResult
	generations []Generation
	scope       []string
	vocabulary  []string
}

func (p *citationProjection) RebuildSet(ctx context.Context, views ViewSet) error {
	vocabulary, err := citationVisibleVocabulary(ctx, p.source)
	if err != nil {
		return err
	}
	_, err = p.buildSet(ctx, views, vocabulary)
	return err
}

func (p *citationProjection) buildSet(ctx context.Context, views ViewSet, vocabulary []string) (citationRequestView, error) {
	started := time.Now()
	scope := views.Databases()
	result, err := rebuildCitations(ctx, vocabulary, views)
	if err != nil {
		p.diagnostic("warn", "projection_rebuild", scope, nil, started, "unavailable", errorCause(err))
		return citationRequestView{}, err
	}
	generations := views.Generations()

	entries, approxBytes := citationBuildFootprint(result, vocabulary)
	if entries > ProjectionMaxEntries || approxBytes > ProjectionMaxRetainedBytes {
		p.diagnostic("warn", "projection_rebuild", scope, generations, started, "refused", CauseProjectionBoundExceeded,
			"entries", entries, "approx_bytes", approxBytes)
		return citationRequestView{}, projectionError(seam.CodeRouteUnavailable, seam.PhaseValidation, seam.RetryExplicitPolicyOnly,
			"The Palace citation projection would exceed its retention bound.", CauseProjectionBoundExceeded)
	}

	p.mu.Lock()
	p.scope = append([]string(nil), scope...)
	p.vocabulary = append([]string(nil), vocabulary...)
	p.generations = generations
	p.state = ProjectionReady
	p.built = result
	p.builtAt = started
	p.rebuildMillis = time.Since(started).Milliseconds()
	p.mu.Unlock()

	p.diagnostic("info", "projection_rebuild", scope, generations, started, "ok", "",
		"sources", result.stats.Sources, "targets", result.stats.Targets, "postings", result.stats.Postings,
		"cross_db", result.stats.CrossDB, "dangling", result.stats.Dangling, "out_of_scope", result.stats.OutOfScope,
		"self_refs", result.stats.SelfRefsSkipped, "entries", entries, "approx_bytes", approxBytes)
	return citationRequestView{result: result, generations: append([]Generation(nil), generations...), scope: append([]string(nil), scope...), vocabulary: append([]string(nil), vocabulary...)}, nil
}

// StampSet reports the built Generation set and state.
func (p *citationProjection) StampSet() ([]Generation, ProjectionState) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return append([]Generation(nil), p.generations...), p.state
}

// Footprint reports this projection's own retained-state accounting.
func (p *citationProjection) Footprint() ProjectionFootprint {
	p.mu.RLock()
	defer p.mu.RUnlock()
	entries, approxBytes := citationBuildFootprint(p.built, p.vocabulary)
	return ProjectionFootprint{
		ProjectionName: citationsProjectionName,
		BuiltSet:       append([]Generation(nil), p.generations...),
		State:          p.state,
		Entries:        entries,
		ApproxBytes:    int64(approxBytes),
		BuiltAt:        p.builtAt.UTC().Format(time.RFC3339Nano),
		RebuildMillis:  p.rebuildMillis,
	}
}

// Discard drops the whole cached set. A set-scoped projection has no single
// database to discard: dropping the set is what "one database's state" means
// when the state is inherently cross-database.
func (p *citationProjection) Discard() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.scope = nil
	p.vocabulary = nil
	p.generations = nil
	p.state = ProjectionEmpty
	p.built = citationRebuildResult{}
	p.builtAt = time.Time{}
	p.rebuildMillis = 0
}

// ensureCurrent answers a query's freshness requirement: current cached state
// for exactly this scope, whose member Generations still match what the
// catalog reports right now. A scope change or any stale member acquires a
// fresh ViewSet and rebuilds before the caller reads anything, which is what
// the witness calls "the stale transition, the rebuild to the new
// Generation". Freshness is Stamped once this returns: the reply is built
// from what was just published, inside this same call (ruling 1).
func (p *citationProjection) ensureCurrent(ctx context.Context, scope []string) (citationRequestView, error) {
	vocabulary, err := citationVisibleVocabulary(ctx, p.source)
	if err != nil {
		return citationRequestView{}, err
	}
	if cached := p.snapshot(); sameScope(cached.scope, scope) && sameScope(cached.vocabulary, vocabulary) && p.freshView(cached) {
		return cached, nil
	}
	views, err := p.source.AcquireViews(ctx, scope)
	if err != nil {
		return citationRequestView{}, err
	}
	defer views.Release()
	return p.buildSet(ctx, views, vocabulary)
}

// snapshot returns the currently published build, its Generations and scope.
// The returned citationRebuildResult's *CitationIndex is never mutated after
// publish (each RebuildSet builds a fresh one), so a caller may read it after
// releasing this lock even if a later RebuildSet replaces p.built underneath.
func (p *citationProjection) snapshot() citationRequestView {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return citationRequestView{result: p.built, generations: append([]Generation(nil), p.generations...), scope: append([]string(nil), p.scope...), vocabulary: append([]string(nil), p.vocabulary...)}
}

func (p *citationProjection) freshView(view citationRequestView) bool {
	if len(view.scope) == 0 {
		return false
	}
	byDatabase := make(map[string]Generation, len(view.generations))
	for _, g := range view.generations {
		byDatabase[g.Database] = g
	}
	for _, name := range view.scope {
		current, err := p.source.CurrentGeneration(context.Background(), name)
		cached, ok := byDatabase[name]
		if err != nil || !ok || cached.Digest != current.Digest {
			return false
		}
	}
	return true
}

func sameScope(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// citationFootprintSize is this projection's own accounting of what it
// holds — postings plus backlink and archive keys — never a snapshot
// measurement. It is a count and a rough byte estimate, not exact.
func citationFootprintSize(result citationRebuildResult) (entries int, approxBytes int) {
	if result.index == nil {
		return 0, 0
	}
	result.index.mu.RLock()
	defer result.index.mu.RUnlock()
	for source, targets := range result.index.forward {
		entries += len(targets)
		approxBytes += citationRefSize(source) * (len(targets) + 1)
		for _, t := range targets {
			approxBytes += citationRefSize(t)
		}
	}
	for target, sources := range result.index.backlinks {
		entries += len(sources)
		approxBytes += citationRefSize(target) * (len(sources) + 1)
	}
	entries += len(result.index.archived)
	approxBytes += len(result.index.archived) * citationRefSize(MemoryRef{})
	return entries, approxBytes
}

func citationRefSize(ref MemoryRef) int { return len(ref.Database) + 8 }

func errorCause(err error) string {
	if typed, ok := err.(seam.TypedError); ok {
		return typed.UnderlyingCause.Type
	}
	return err.Error()
}

// diagnostic logs module palace.citations, one of projection_rebuild or
// projection_read, so a rebuild is traceable through gormlin --debug with no
// source edit (contracts/catalog/palace-citations.v1.md, "Diagnostics").
func (p *citationProjection) diagnostic(level, operation string, scope []string, generations []Generation, started time.Time, outcome, cause string, extra ...any) {
	if p == nil || p.log == nil {
		return
	}
	args := []any{"module", string(seam.ModulePalaceCitations), "operation", operation,
		"projection", citationsProjectionName, "scope", scope,
		"duration_ms", time.Since(started).Milliseconds(), "outcome", outcome, "cause", cause}
	for _, g := range generations {
		args = append(args, "generation_"+g.Database+"_sequence", g.Sequence,
			"generation_"+g.Database+"_digest", projectionDigestPrefix(g.Digest))
	}
	args = append(args, extra...)
	if level == "warn" {
		p.log.Warn("palace citations projection", args...)
		return
	}
	p.log.Info("palace citations projection", args...)
}
