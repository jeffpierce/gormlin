package jobcontrol

import (
	"context"
	"time"
)

// outputOpenTimeout bounds opening a job's output: a few durable writes. Opening
// never waits for the reading of retained jobs (EstablishOutputQuota runs it in
// the background), and the job's own lifetime (stop, foreground deadline,
// shutdown) ends the wait.
const outputOpenTimeout = 2 * time.Minute

func outputOpenContext(launchCtx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(launchCtx, outputOpenTimeout)
}

// quotaEstablisher is an output store that reads the retained output quota in
// the background, once for the life of its jobs authority.
type quotaEstablisher interface {
	EstablishQuota(context.Context) error
}

// EstablishOutputQuota has the output store read what the retained command jobs
// have reserved, in the background and off every job's deadline. A job admitted
// meanwhile opens its output at once and reserves against the total so far.
// Shutdown cancels the reading and waits for it to return.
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
		_ = store.EstablishQuota(ctx) // the store logs its result or each failed attempt; it retries until ctx ends
	}()
}
