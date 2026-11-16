package jobcontrol

import (
	"context"
	"time"
)

// outputOpenTimeout bounds opening a job's output. Opening may wait for the
// output quota being established at start, so the job's own lifetime (stop,
// foreground deadline, shutdown) ends the wait, not the bound for one durable
// write.
const outputOpenTimeout = 2 * time.Minute

func outputOpenContext(launchCtx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(launchCtx, outputOpenTimeout)
}

// quotaEstablisher is an output store that reads the retained output quota
// once for the life of its jobs authority.
type quotaEstablisher interface {
	EstablishQuota(context.Context) error
}

// EstablishOutputQuota has the output store read what the retained jobs have
// reserved, once, off every job's deadline. A job admitted meanwhile waits for
// that reading when it opens its output. Shutdown cancels the reading and
// waits for it to return.
func (a *Authority) EstablishOutputQuota() {
	store, ok := a.OutputStore.(quotaEstablisher)
	if !ok {
		return
	}
	a.admitMu.RLock()
	defer a.admitMu.RUnlock()
	if a.closing.Load() {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.mu.Lock()
	if a.quotaCancel != nil {
		a.mu.Unlock()
		cancel()
		return
	}
	a.quotaCancel = cancel
	a.controls.Add(1)
	a.mu.Unlock()
	go func() {
		defer a.controls.Done()
		defer cancel()
		_ = store.EstablishQuota(ctx) // the store logs its receipt or failure
	}()
}
