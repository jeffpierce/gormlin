package jobcontrol

import (
	"context"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadActiveCommandJobs snapshots the authority-owned live map. It deliberately
// avoids process/capture pointers; those are worker-owned and not synchronized
// for aggregate readers. Durable terminal rows are checked by the caller after
// this sample so settlement wins races with this observation.
func (a *Authority) ReadActiveCommandJobs(ctx context.Context) (seam.CommandJobActivitySnapshot, error) {
	if err := ctx.Err(); err != nil {
		return seam.CommandJobActivitySnapshot{}, err
	}
	now := time.Now().UTC()
	a.mu.Lock()
	closing := a.closing.Load()
	items := make([]seam.CommandJobActivity, 0, len(a.live))
	for _, e := range a.live {
		job := e.job
		items = append(items, seam.CommandJobActivity{
			JobTarget: job.JobTarget, Owner: job.Owner,
			PrincipalID: job.Producer.PrincipalID, HostID: job.Producer.HostID,
			OperationID: job.Producer.OperationID, StandingAgentID: job.Producer.StandingAgentID,
			ConversationID:  job.Producer.ConversationID,
			ProcessComplete: e.processComplete.Load(), Shutdown: e.shutdown.Load(),
		})
	}
	a.mu.Unlock()
	sort.Slice(items, func(i, j int) bool {
		if items[i].JobID == items[j].JobID {
			return items[i].JobAttemptID < items[j].JobAttemptID
		}
		return items[i].JobID < items[j].JobID
	})
	truncated := len(items) > seam.JobMaxActive
	if truncated {
		items = items[:seam.JobMaxActive]
	}
	return seam.CommandJobActivitySnapshot{
		Jobs: items, ObservedAt: now, Available: !closing,
		Closing: closing, Truncated: truncated,
	}, nil
}

var _ seam.CommandJobActivityReader = (*Authority)(nil)
