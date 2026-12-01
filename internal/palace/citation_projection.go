// ported from the earlier implementation.
//
// Only the pure helpers port from the earlier file: citationTargets is
// superseded by the inline resolved+dangling append in citation_rebuild.go,
// and its known-database vocabulary builder is superseded by
// ProjectionSource.DatabaseNames. Everything else in the earlier
// file is deleted rather than adapted, because it is hook-driven or
// byte-writing and this seam admits neither: MemoryWritten, MemoryDeleted,
// MemoryArchived, reconcileCitationDelta, the delta memo (LastCitationDelta,
// rememberCitationDelta/forgetCitationDelta/cloneCitationDelta),
// citationRevision, citationExists, registerEngine and
// rebuildEngineCitationsLocked.
//
// citationProjection itself, and EnsureCitationProjectionLoaded's replacement,
// are Gormlin-native: this is the seam's SetProjection implementation
// — RebuildSet,
// StampSet, Footprint, Discard, plus ensureCurrent, the stale-then-rebuild
// path a query takes before it answers. citation_service.go, split off at
// this file's function boundary for the 300-line file limit, holds the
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
	gates         map[string]*citationRebuildGate
	budgetEntries int
	budgetBytes   int
	cacheLease    *citationLease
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
	lease       *citationLease
}

func (p *citationProjection) RebuildSet(ctx context.Context, views ViewSet) error {
	scope := views.Databases()
	current := views
	owned := false
	defer func() {
		if owned {
			current.Release()
		}
	}()
	started := time.Now()
	for attempt := 1; ; attempt++ {
		err := p.rebuildCitationSet(ctx, current)
		if err != citationRebuildRetry {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if p.source == nil {
			return projectionUnavailable("The Palace citation projection source is unavailable.", CauseProjectionUnavailable)
		}
		if owned {
			current.Release()
			owned = false
		}
		current, err = p.source.AcquireViews(ctx, scope)
		if err != nil {
			return err
		}
		owned = true
		p.diagnostic("info", "projection_rebuild", scope, current.Generations(), started, "retrying", "citation_inputs_changed",
			"attempt", attempt, "effect", "read_again_with_current_views", "receipt", true)
	}
}

func (p *citationProjection) rebuildCitationSet(ctx context.Context, views ViewSet) error {
	gate, release, err := p.enterCitationRebuild(ctx, views.Databases())
	if err != nil {
		return err
	}
	defer release()
	vocabulary, vocabularyLease, err := p.citationVisibleVocabulary(ctx)
	if err != nil {
		return err
	}
	defer vocabularyLease.release()
	built, err := p.buildSet(ctx, views, vocabulary, gate)
	if err == nil {
		built.release()
	}
	return err
}

func (p *citationProjection) buildSet(ctx context.Context, views ViewSet, vocabulary []string, gate *citationRebuildGate) (citationRequestView, error) {
	started := time.Now()
	scope := views.Databases()
	lease := p.newCitationLease()
	owned := true
	defer func() {
		if owned {
			lease.release()
		}
	}()
	if err := lease.reserve(ctx, len(scope)+len(vocabulary), 4096); err != nil {
		return citationRequestView{}, err
	}
	for _, names := range [][]string{scope, vocabulary} {
		for _, name := range names {
			if len(name) > (ProjectionMaxRetainedBytes-512)/8 {
				return citationRequestView{}, citationBoundExceeded()
			}
			if err := lease.reserve(ctx, 0, 512+len(name)*8); err != nil {
				return citationRequestView{}, err
			}
		}
	}
	result, err := rebuildCitations(ctx, vocabulary, views, lease)
	if err != nil {
		p.diagnostic("warn", "projection_rebuild", scope, nil, started, "unavailable", errorCause(err))
		return citationRequestView{}, err
	}
	generations := views.Generations()

	entries, approxBytes := citationBuildFootprint(result, vocabulary)
	if entries > ProjectionMaxEntries || approxBytes > ProjectionMaxRetainedBytes || entries > lease.entries || approxBytes > lease.bytes {
		p.diagnostic("warn", "projection_rebuild", scope, generations, started, "refused", CauseProjectionBoundExceeded,
			"entries", entries, "approx_bytes", approxBytes)
		return citationRequestView{}, projectionError(seam.CodeRouteUnavailable, seam.PhaseValidation, seam.RetryExplicitPolicyOnly,
			"The Palace citation projection would exceed its retention bound.", CauseProjectionBoundExceeded)
	}

	if err := ctx.Err(); err != nil {
		return citationRequestView{}, err
	}
	currentVocabulary, currentLease, err := p.citationVisibleVocabulary(ctx)
	if err != nil {
		return citationRequestView{}, err
	}
	defer currentLease.release()
	if !sameScope(currentVocabulary, vocabulary) {
		return citationRequestView{}, citationRebuildRetry
	}
	fresh, err := p.freshView(ctx, citationRequestView{scope: scope, generations: generations})
	if err != nil {
		return citationRequestView{}, err
	}
	if !fresh {
		return citationRequestView{}, citationRebuildRetry
	}
	p.mu.Lock()
	if err := ctx.Err(); err != nil {
		p.mu.Unlock()
		return citationRequestView{}, err
	}
	if gate.discarded {
		p.mu.Unlock()
		return citationRequestView{}, citationRebuildRetry
	}
	oldLease := p.cacheLease
	lease.retainLocked()
	p.cacheLease = lease
	oldLease.releaseLocked()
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
	owned = false
	return citationRequestView{result: result, generations: append([]Generation(nil), generations...), scope: append([]string(nil), scope...), vocabulary: append([]string(nil), vocabulary...), lease: lease}, nil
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
	// Includes the cached result, in-flight rebuilds and old results still
	// leased by readers; reservations are conservative, not heap profiling.
	entries, approxBytes := p.budgetEntries, p.budgetBytes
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
	for _, gate := range p.gates {
		gate.discarded = true
	}
	p.cacheLease.releaseLocked()
	p.cacheLease = nil
	p.scope = nil
	p.vocabulary = nil
	p.generations = nil
	p.state = ProjectionEmpty
	p.built = citationRebuildResult{}
	p.builtAt = time.Time{}
	p.rebuildMillis = 0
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

func errorCause(err error) string {
	if typed, ok := err.(seam.TypedError); ok {
		return typed.UnderlyingCause.Type
	}
	return err.Error()
}

// diagnostic logs module palace.citations, one of projection_rebuild or
// projection_read, so a rebuild is traceable through gormlin --debug with no
// source edit.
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
