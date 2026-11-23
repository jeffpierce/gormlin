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
	return l.submitRecovery(which, corr, job, false, nil)
}
func (l *Lanes) submitRecovery(which seam.AdmissionLane, corr string, job func(context.Context), closeSafe bool, captured context.Context) (bool, *seam.Rejection) {
	if !which.Valid() {
		return false, l.reject(which, corr, seam.RejectInvalidTarget, 0)
	}
	l.mu.Lock()
	if l.closed || (l.closing && !closeSafe) {
		l.mu.Unlock()
		return false, l.reject(which, corr, seam.RejectShuttingDown, 0)
	}
	jobCtx := l.jobCtx
	if closeSafe {
		jobCtx = l.lifetime
	}
	if captured != nil {
		jobCtx = captured
	}
	if jobCtx.Err() != nil {
		l.mu.Unlock()
		return false, l.reject(which, corr, seam.RejectShuttingDown, 0)
	}
	schema := l.marks[corr].schema // what the serve-time receipt names (lanes_hold.go)
	l.recoveryWg.Add(1)            // fenced against Close by mu
	l.activeJobs++
	l.pendingJobs++
	if !closeSafe {
		l.ordinaryJobs++
	}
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
		l.runJob(which, laneJob{ctx: jobCtx, closeSafe: closeSafe, corr: corr, fn: job, enqueuedAt: started, recovery: true, schema: schema})
	}()
	return true, nil
}
