package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) readCommandJobActivity(ctx context.Context) seam.CommandJobActivitySnapshot {
	if s.commandJobActivity == nil {
		return seam.CommandJobActivitySnapshot{ObservedAt: time.Now().UTC()}
	}
	snapshot, err := s.commandJobActivity.ReadActiveCommandJobs(ctx)
	if err != nil {
		return seam.CommandJobActivitySnapshot{ObservedAt: time.Now().UTC()}
	}
	return snapshot
}

// observeCommandJobs counts running command jobs from their job files. A
// running file with no matching live process is uncertain, never running.
func (s *Store) observeCommandJobs(_ context.Context, activity seam.CommandJobActivitySnapshot) (running, holds, uncertain int, err error) {
	jobs, err := s.ledger.Homes().Jobs.List("command")
	if err != nil {
		return 0, 0, 0, fmt.Errorf("global work command-job read: %w", err)
	}
	count := 0
	for _, job := range jobs {
		if job.State != jobfiles.StateRunning {
			continue
		}
		count++
		if count > maxGlobalWorkCandidates {
			return 0, 0, 0, fmt.Errorf("global work command-job read exceeded bound %d", maxGlobalWorkCandidates)
		}
		var record seam.JobRecord
		if err := json.Unmarshal(job.Body, &record); err != nil {
			return 0, 0, 0, fmt.Errorf("global work command-job %s record is invalid: %w", job.ID, err)
		}
		var live *seam.CommandJobActivity
		for i := range activity.Jobs {
			item := &activity.Jobs[i]
			if item.JobTarget == record.JobTarget {
				live = item
				break
			}
		}
		if !activity.Available || activity.Closing || activity.Truncated || live == nil ||
			live.Owner != record.Owner || live.PrincipalID != record.Producer.PrincipalID ||
			live.HostID != record.Producer.HostID || live.OperationID != record.Producer.OperationID ||
			live.StandingAgentID != record.Producer.StandingAgentID || live.ConversationID != record.Producer.ConversationID {
			uncertain++
			continue
		}
		if live.ProcessComplete || live.Shutdown {
			uncertain++
		} else {
			running++
		}
	}
	return running, holds, uncertain, nil
}
