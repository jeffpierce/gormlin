package bridge

import (
	"fmt"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxUnsettledCallbackLabels = 16

func (l *Lanes) trackJob(which seam.AdmissionLane, j laneJob) (uint64, time.Time) {
	startedAt := time.Now()
	l.mu.Lock()
	l.nextJobID++
	jobID := l.nextJobID
	l.active[jobID] = activeLaneJob{lane: which, corr: j.corr, recovery: j.recovery}
	l.mu.Unlock()
	l.log.Info("job.started", "module", j.logModule(), "lane", string(which),
		"correlation_id", j.corr, "recovery", j.recovery)
	return jobID, startedAt
}

func (l *Lanes) settleJob(jobID uint64, which seam.AdmissionLane, j laneJob, startedAt time.Time) {
	var ctxErr error
	if j.ctx != nil { ctxErr = j.ctx.Err() }
	l.mu.Lock()
	delete(l.active, jobID)
	delete(l.marks, j.corr)
	l.pendingJobs--
	if !j.closeSafe { l.ordinaryJobs--; l.signalOrdinaryLocked() }
	l.mu.Unlock()
	l.log.Info("job.settled", "module", j.logModule(), "lane", string(which),
		"correlation_id", j.corr, "recovery", j.recovery,
		"elapsed_ms", time.Since(startedAt).Milliseconds(), "context_canceled", ctxErr != nil)
}

func (l *Lanes) logUnsettledSnapshot(cause error) {
	l.mu.Lock()
	active := make([]string, 0, len(l.active))
	for _, job := range l.active {
		kind := "lane-callback"
		if job.recovery {
			kind = "recovery-callback"
		}
		label := fmt.Sprintf("%s:%s:%s", kind, job.lane, job.corr)
		if len(label) > 192 {
			label = label[:192]
		}
		active = append(active, label)
	}
	queued := map[string]int{
		string(seam.LaneCommand):    len(l.command.queue),
		string(seam.LaneCancel):     len(l.cancel.queue),
		string(seam.LaneDiagnostic): len(l.diagnostic.queue),
	}
	activeCount := len(active)
	l.mu.Unlock()
	sort.Strings(active)
	if len(active) > maxUnsettledCallbackLabels {
		active = active[:maxUnsettledCallbackLabels]
	}
	l.log.Warn("close.unsettled", "module", string(seam.ModuleBridge), "cause", cause.Error(),
		"active_count", activeCount, "active_callbacks", active, "queued_by_lane", queued)
}
