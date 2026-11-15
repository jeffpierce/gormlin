package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) readCommandJobActivity(ctx context.Context) (seam.CommandJobActivitySnapshot, *seam.GlobalWorkIssue) {
	if s.commandJobActivity == nil {
		return seam.CommandJobActivitySnapshot{ObservedAt: time.Now().UTC()}, &seam.GlobalWorkIssue{Reader: "command_job_activity", Cause: "activity reader is not installed"}
	}
	snapshot, err := s.commandJobActivity.ReadActiveCommandJobs(ctx)
	if err != nil {
		return seam.CommandJobActivitySnapshot{ObservedAt: time.Now().UTC()}, &seam.GlobalWorkIssue{Reader: "command_job_activity", Cause: safeDependencyCause(err)}
	}
	if !snapshot.Available || snapshot.Closing || snapshot.Truncated {
		return snapshot, &seam.GlobalWorkIssue{Reader: "command_job_activity", Cause: fmt.Sprintf("snapshot unavailable (available=%t closing=%t truncated=%t)", snapshot.Available, snapshot.Closing, snapshot.Truncated)}
	}
	return snapshot, nil
}

// observeCommandJobs counts running command jobs from their job files. A
// running file with no matching live process is unobserved, never running.
func (s *Store) observeCommandJobs(_ context.Context, activity seam.CommandJobActivitySnapshot) (running, holds, unobserved int, err error) {
	jobs, err := s.homes.Jobs.List("command")
	if err != nil {
		return 0, 0, 0, fmt.Errorf("global work command-job read: %w", err)
	}
	count := 0
	reasons := ""
	defer func() { s.noteCommandJobReasons(reasons) }()
	for _, job := range jobs {
		if job.State != jobfiles.StateRunning {
			continue
		}
		count++
		if count > maxGlobalWorkCandidates {
			return 0, 0, 0, fmt.Errorf("global work command-job read exceeded bound %d", maxGlobalWorkCandidates)
		}
		// A command job file's body is {"record": JobRecord, ...} (internal/jobs body), not the record itself.
		var wrapped struct {
			Record seam.JobRecord `json:"record"`
		}
		if err := json.Unmarshal(job.Body, &wrapped); err != nil {
			return 0, 0, 0, fmt.Errorf("global work command-job %s record is invalid: %w", job.ID, err)
		}
		record := wrapped.Record
		var live *seam.CommandJobActivity
		for i := range activity.Jobs {
			item := &activity.Jobs[i]
			if item.JobTarget == record.JobTarget {
				live = item
				break
			}
		}
		if !activity.Available || activity.Closing || activity.Truncated || live == nil {
			unobserved++
			reasons += fmt.Sprintf("%s:no_live_match(available=%t closing=%t truncated=%t live_jobs=%d) ", job.ID, activity.Available, activity.Closing, activity.Truncated, len(activity.Jobs))
			continue
		}
		if live.ProcessComplete || live.Shutdown {
			unobserved++
			reasons += fmt.Sprintf("%s:process_complete=%t shutdown=%t ", job.ID, live.ProcessComplete, live.Shutdown)
		} else {
			running++
		}
	}
	return running, holds, unobserved, nil
}

// noteCommandJobReasons says once per change why a running command-job file is not counted as running work.
func (s *Store) noteCommandJobReasons(reasons string) {
	s.globalWorkMu.Lock()
	same := reasons == s.globalWorkJobReasons
	s.globalWorkJobReasons = reasons
	s.globalWorkMu.Unlock()
	if !same && reasons != "" {
		s.log.Debug("global work: running command jobs not counted", "module", "conversation", "reasons", reasons)
	}
}
