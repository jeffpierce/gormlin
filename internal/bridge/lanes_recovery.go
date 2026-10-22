package bridge

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// SubmitRecovery admits a longer provider round trip without occupying a
// short lane drainer. Valid work is never refused for a concurrency ceiling;
// the lifetime context and Close own cancellation and settlement.
func (l *Lanes) SubmitRecovery(which seam.AdmissionLane, corr string, job func(context.Context)) (bool, *seam.Rejection) {
	if !which.Valid() {
		return false, l.reject(which, corr, seam.RejectInvalidTarget, 0)
	}
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return false, l.reject(which, corr, seam.RejectShuttingDown, 0)
	}
	l.recoveryWg.Add(1) // fenced against Close by mu
	l.activeJobs++
	l.pendingJobs++
	active := l.activeJobs
	l.mu.Unlock()
	started := time.Now()
	l.log.Info("recovery.admitted", "module", "bridge", "lane", which,
		"correlation_id", corr, "active", active, "bound", 0)
	go func() {
		defer l.recoveryWg.Done()
		defer func() {
			l.mu.Lock()
			l.activeJobs--
			active := l.activeJobs
			l.mu.Unlock()
			l.log.Info("recovery.settled", "module", "bridge", "lane", which,
				"correlation_id", corr, "active", active, "elapsed_ms", time.Since(started).Milliseconds())
		}()
		l.runJob(which, laneJob{corr: corr, fn: job, enqueuedAt: started, recovery: true})
	}()
	return true, nil
}
