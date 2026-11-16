package jobcontrol

import "github.com/jeffpierce/gormlin/internal/seam"

// endsInForeground reports whether a job's own turn still waited on it when it
// ended. A job moved to the background (its waiter transferred) ends as a
// background job: the terminal observer is told, as for any background job.
// The durable waiter decides, so a move recorded just before the end counts
// even if this process has not yet seen it.
func (a *Authority) endsInForeground(e *execution) bool {
	if e.transferred == nil {
		return false
	}
	select {
	case <-e.transferred:
		return false
	default:
	}
	repo, ok := a.Store.(seam.ForegroundJobRepository)
	if !ok || e.waiter.WaiterID == "" {
		return true
	}
	ctx, cancel := durableContext()
	defer cancel()
	waiter, err := repo.ReadWaiter(ctx, e.waiter)
	return err != nil || waiter.TransferCommandID == ""
}
