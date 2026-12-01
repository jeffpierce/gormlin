package bridge

import "github.com/jeffpierce/gormlin/internal/seam"

// Retire stops lane admission and cancels the shared job context immediately.
// It returns the exact number of admitted jobs still unsettled at this edge;
// Close can later wait for those callbacks to acknowledge cancellation.
func (l *Lanes) Retire() int {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return 0
	}
	l.closed = true
	cancelled := l.pendingJobs
	// Publish terminal shutdown before canceling jobs so their observers can
	// distinguish host shutdown from a reversible close.
	l.lifetimeCancel()
	l.jobCancel()
	if !l.closeStarted {
		l.closeStarted = true
		go func() {
			l.workWg.Wait()
			l.waitIngress()
			close(l.closeDone)
		}()
	}
	l.mu.Unlock()
	l.log.Debug("lane retirement signaled", seam.LogKeyModule, string(seam.ModuleBridge),
		"cause", "host_shutdown", "pending_jobs", cancelled)
	return cancelled
}
