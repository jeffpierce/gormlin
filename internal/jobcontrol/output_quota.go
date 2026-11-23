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
// Shutdown cancels the reading and waits for it to return. Every way out logs:
// the reading started, ended, or was not started and why.
func (a *Authority) EstablishOutputQuota() {
	store, ok := a.OutputStore.(quotaEstablisher)
	if !ok {
		a.Logger.Warn("job output quota reading not started", "cause", "output store cannot read retained output",
			"effect", "captures reserve against the total of this run only; retained output is not counted")
		return
	}
	a.admitMu.RLock()
	defer a.admitMu.RUnlock()
	if a.closing.Load() {
		a.Logger.Info("job output quota reading not started", "cause", "jobs authority is closing")
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.mu.Lock()
	if a.quotaCancel != nil {
		a.mu.Unlock()
		cancel()
		a.Logger.Info("job output quota reading not started", "cause", "a reading was already started for this authority")
		return
	}
	a.quotaCancel = cancel
	a.controls.Add(1)
	a.mu.Unlock()
	go func() {
		defer a.controls.Done()
		defer cancel()
		began := time.Now()
		a.Logger.Info("job output quota reading goroutine started")
		// The store logs the result ("job output quota established"), each failed
		// attempt (it retries until ctx ends) and a reading skipped because one
		// already ran; this line is the goroutine's own exit.
		err := store.EstablishQuota(ctx)
		if err != nil && ctx.Err() != nil {
			a.Logger.Info("job output quota reading goroutine stopped by shutdown", "elapsed_ms", time.Since(began).Milliseconds())
			return
		}
		if err != nil {
			a.Logger.Warn("job output quota reading goroutine ended without a result", "cause", err.Error(), "elapsed_ms", time.Since(began).Milliseconds(),
				"effect", "retained output is not counted this run; captures reserve against the total so far")
			return
		}
		a.Logger.Info("job output quota reading goroutine ended", "elapsed_ms", time.Since(began).Milliseconds())
	}()
}
