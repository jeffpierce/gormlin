package palace

// whiff_pipeline_views.go — Gormlin-native. How a whiff run takes its one
// ViewSet without waiting on the Store past its budget.
//
// The Store hands Views out under its own lock, which a write holds while it
// commits; a run cannot interrupt that wait. So the acquisition runs beside the
// run's other preparation, the run stops waiting for it when its budget ends,
// and a set that arrives after the run stopped waiting is released as soon as
// it arrives, so nothing is held past a Generation by a run that has returned.

type whiffAcquired struct {
	set ViewSet
	err error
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
		set, err := source.AcquireViews(ctx, names)
		done <- whiffAcquired{set: set, err: err}
	}()
	return done
}

// finishAcquire waits for the set within the run's budget. A refusal while the
// budget still runs is lost context (the databases could not be read) and is
// counted once; a budget that ended first is reported by the run itself.
func (r *whiffRun) finishAcquire(done chan whiffAcquired) {
	if done == nil {
		return
	}
	select {
	case got := <-done:
		if got.err == nil && got.set != nil {
			r.set = got.set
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
