package palace

import (
	"context"
	"maps"
	"slices"
)

// whiff_pipeline_views.go — Gormlin-native. How a whiff run takes its one
// ViewSet while the Store may be busy.
//
// The Store hands Views out under its own lock, which a write holds while it
// commits; a run cannot interrupt that wait. So the acquisition runs beside the
// run's other preparation and the run waits for it to arrive; a caller that
// cancels first ends the run, and a set that arrives after that is released as
// soon as it arrives, so nothing is held past a Generation by a run that has
// returned.

type whiffAcquired struct {
	set    ViewSet
	err    error
	failed map[string]string // databases the per-database fallback could not read
}

// startAcquire begins acquiring the run's ViewSet, or returns nil when the run
// has no source or no databases to read.
func (r *whiffRun) startAcquire(databases []string) chan whiffAcquired {
	if r.source == nil || len(databases) == 0 {
		return nil
	}
	done := make(chan whiffAcquired, 1)
	source, ctx, names := r.source, r.ctx, append([]string(nil), databases...)
	go func() {
		set, named, err := acquireViewsNaming(ctx, source, names)
		var failed map[string]string
		if err != nil && len(names) > 1 && ctx.Err() == nil {
			// One unreadable database must not cost the others their Views.
			if set != nil {
				set.Release()
			}
			if set, failed = acquireEachView(ctx, source, names, named); set != nil {
				err = nil
			}
		}
		done <- whiffAcquired{set: set, err: err, failed: failed}
	}()
	return done
}

// acquireViewsNaming acquires the set and, when the source can say, names the
// member that failed it, so the fallback never reads that member twice. Only
// the Store itself can say: a wrapper that embeds it overrides AcquireViews,
// and the promoted method would skip the wrapper.
func acquireViewsNaming(ctx context.Context, source ProjectionSource, names []string) (ViewSet, string, error) {
	if store, ok := source.(*Store); ok {
		return store.acquireViewsNaming(ctx, names, ProjectionMaxViewSetDatabases)
	}
	set, err := source.AcquireViews(ctx, names)
	return set, "", err
}

// finishAcquire waits for the set. A refusal while the caller still waits is
// lost context (the databases could not be read) and is counted once; a caller
// that cancelled first is reported by the run itself.
func (r *whiffRun) finishAcquire(done chan whiffAcquired) {
	if done == nil {
		return
	}
	select {
	case got := <-done:
		if got.err == nil && got.set != nil {
			r.set = got.set
			for _, name := range r.set.Databases() {
				delete(got.failed, name)
			}
			for _, name := range slices.Sorted(maps.Keys(got.failed)) {
				r.leaveOut(got.failed[name], name, -1)
			}
			return
		}
		if got.set != nil {
			got.set.Release()
		}
		if r.ctx.Err() == nil {
			r.viewsFailed = true
			r.failRetrieval("view_unavailable", "", -1)
		}
	case <-r.ctx.Done():
		go func() {
			if got := <-done; got.set != nil {
				got.set.Release()
			}
		}()
	}
}
