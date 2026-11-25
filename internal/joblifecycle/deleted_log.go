package joblifecycle

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// DeleteReferences names the goals whose records still name a job that was
// just deleted. It is read after the delete, for the log only: a goal keeps its
// own record of the work and lists a job whose file is gone by id.
type DeleteReferences func(context.Context, jobfiles.Job) (goalIDs []string, err error)

// SetDeleteReferences installs the reader the "job deleted" line uses.
func (s *Service) SetDeleteReferences(read DeleteReferences) {
	s.mu.Lock()
	s.deleteRefs = read
	s.mu.Unlock()
}

// logDeleted writes the receipt of one finished delete, after the lifecycle
// lock is released. linked_references_left counts the goal records that still
// name the job; goal_id is the goal the job belonged to, if any.
func (s *Service) logDeleted(ctx context.Context, job jobfiles.Job, by string) {
	s.mu.Lock()
	read := s.deleteRefs
	s.mu.Unlock()
	args := []any{"module", "jobs", "receipt", true, "action", "delete", "job_id", job.ID, "kind", job.Kind, "title", job.Title, "by", by}
	var tagged struct {
		GoalID string `json:"goal_id"`
	}
	_ = json.Unmarshal(job.Body, &tagged) // a DAG run records its goal in its body; other kinds have none there
	goalID := tagged.GoalID
	if read == nil {
		args = append(args, "references_unread", "no goal references reader is installed")
	} else {
		started := time.Now()
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		goals, err := read(rctx, job)
		cancel()
		args = append(args, "references_ms", time.Since(started).Milliseconds())
		if err != nil {
			args = append(args, "references_error", err.Error())
		}
		if goalID == "" && len(goals) > 0 {
			goalID = goals[0]
		}
		if len(goals) > 1 {
			args = append(args, "goal_ids", goals)
		}
		args = append(args, "linked_references_left", len(goals))
	}
	if goalID != "" {
		args = append(args, "goal_id", goalID)
	}
	s.log.Info("job deleted, references left", args...)
}
