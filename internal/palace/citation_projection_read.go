package palace

import "context"

// ensureCurrent answers a query's freshness requirement: current cached state
// for exactly this scope, whose member Generations still match what the
// catalog reports right now. A scope change or any stale member acquires a
// fresh ViewSet and rebuilds before the caller reads anything, which is what
// the witness calls "the stale transition, the rebuild to the new
// Generation". Freshness is Stamped once this returns: the reply is built
// from what was just published, inside this same call.
func (p *citationProjection) ensureCurrent(ctx context.Context, scope []string) (citationRequestView, error) {
	for {
		vocabulary, vocabularyLease, err := p.citationVisibleVocabulary(ctx)
		if err != nil {
			return citationRequestView{}, err
		}
		cached := p.snapshot()
		matches := sameScope(cached.scope, scope) && sameScope(cached.vocabulary, vocabulary)
		if matches {
			matches, err = p.freshView(ctx, cached)
		}
		vocabularyLease.release()
		if err != nil {
			cached.release()
			return citationRequestView{}, err
		}
		if matches {
			return cached, nil
		}
		cached.release()
		gate, release, err := p.enterCitationRebuild(ctx, scope)
		if err != nil {
			return citationRequestView{}, err
		}
		result, err := p.citationBuildAfterAdmission(ctx, scope, gate)
		release()
		if err == citationRebuildRetry {
			continue
		}
		return result, err
	}
}

func (p *citationProjection) citationBuildAfterAdmission(ctx context.Context, scope []string, gate *citationRebuildGate) (citationRequestView, error) {
	vocabulary, vocabularyLease, err := p.citationVisibleVocabulary(ctx)
	if err != nil {
		return citationRequestView{}, err
	}
	defer vocabularyLease.release()
	cached := p.snapshot()
	matches := sameScope(cached.scope, scope) && sameScope(cached.vocabulary, vocabulary)
	if matches {
		matches, err = p.freshView(ctx, cached)
	}
	if err != nil {
		cached.release()
		return citationRequestView{}, err
	}
	if matches {
		return cached, nil
	}
	cached.release()
	var views ViewSet
	if wide, ok := p.source.(interface {
		AcquireViewsUpTo(context.Context, []string, int) (ViewSet, error)
	}); ok {
		views, err = wide.AcquireViewsUpTo(ctx, scope, CitationMaxScopeDatabases)
	} else {
		views, err = p.source.AcquireViews(ctx, scope)
	}
	if err != nil {
		return citationRequestView{}, err
	}
	defer views.Release()
	return p.buildSet(ctx, views, vocabulary, gate)
}

// snapshot returns the currently published build, its Generations and scope.
// The returned citationRebuildResult's *CitationIndex is never mutated after
// publish (each RebuildSet builds a fresh one), so a caller may read it after
// releasing this lock even if a later RebuildSet replaces p.built underneath.
func (p *citationProjection) snapshot() citationRequestView {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cacheLease.retainLocked()
	return citationRequestView{result: p.built, generations: p.generations, scope: p.scope, vocabulary: p.vocabulary, lease: p.cacheLease}
}

func (p *citationProjection) freshView(ctx context.Context, view citationRequestView) (bool, error) {
	if len(view.scope) == 0 {
		return false, nil
	}
	byDatabase := make(map[string]Generation, len(view.generations))
	for _, g := range view.generations {
		byDatabase[g.Database] = g
	}
	for _, name := range view.scope {
		current, err := p.source.CurrentGeneration(ctx, name)
		cached, ok := byDatabase[name]
		if err != nil {
			return false, err
		}
		if !ok || cached != current {
			return false, nil
		}
	}
	return true, nil
}
