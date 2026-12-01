package conversation

import (
	"context"
	"fmt"
	"time"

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
	if !snapshot.Available || snapshot.Closing {
		return snapshot, &seam.GlobalWorkIssue{Reader: "command_job_activity", Cause: fmt.Sprintf("snapshot unavailable (available=%t closing=%t)", snapshot.Available, snapshot.Closing), Closing: snapshot.Closing}
	}
	return snapshot, nil
}

// observeCommandJobs counts the command jobs the job owner is running in this
// process. A job whose process has ended or that is shutting down is still
// being settled by its owner and is counted as unobserved, not as running.
// A job file left running by an earlier process is not read here: the job
// owner settles it at start.
func (s *Store) observeCommandJobs(activity seam.CommandJobActivitySnapshot, available bool) (running, unobserved int) {
	reasons := ""
	defer func() { s.noteCommandJobReasons(reasons) }()
	if !available {
		return 0, 0
	}
	for _, job := range activity.Jobs {
		if job.ProcessComplete || job.Shutdown {
			unobserved++
			reasons += fmt.Sprintf("%s:process_complete=%t shutdown=%t ", job.JobID, job.ProcessComplete, job.Shutdown)
			continue
		}
		running++
	}
	return running, unobserved
}

// noteCommandJobReasons says once per change why a live command job is not counted as running work.
func (s *Store) noteCommandJobReasons(reasons string) {
	s.globalWorkMu.Lock()
	same := reasons == s.globalWorkJobReasons
	s.globalWorkJobReasons = reasons
	s.globalWorkMu.Unlock()
	if !same && reasons != "" && s.log != nil {
		s.log.Debug("global work: live command jobs not counted as running", "module", "conversation", "reasons", reasons)
	}
}
