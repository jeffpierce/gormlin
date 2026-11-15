package dag

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// VerifyJobDeletion checks child-result obligations retained by this run.
// Missing child evidence is unknown, not proof that its result was delivered.
func (s *Store) VerifyJobDeletion(ctx context.Context, job jobfiles.Job) error {
	if s == nil || s.homes == nil || s.homes.Jobs == nil || s.conversations == nil {
		return fmt.Errorf("Jobs result owners are unavailable")
	}
	use, err := s.beginDeletionGuardUse()
	if err != nil {
		return err
	}
	defer use.finish()
	var run runDoc
	if err := json.Unmarshal(job.Body, &run); err != nil {
		return fmt.Errorf("read retained Jobs run: %w", err)
	}
	if job.Kind != kindDAG || string(run.RunID) != job.ID || run.Parent.ConversationID == "" || run.Parent.StandingAgentID == "" || job.Owner.ConversationID != string(run.Parent.ConversationID) || job.Owner.StandingAgentID != string(run.Parent.StandingAgentID) {
		return fmt.Errorf("Jobs run identity or parent is inconsistent")
	}
	if !terminalGoalDAGRun(run.State) || envelopeState(&run) != job.State {
		return fmt.Errorf("Jobs run has not reached a verified terminal state")
	}
	if run.GoalID != "" {
		return fmt.Errorf("the linked goal's consumption of this run has not been verified")
	}
	for _, task := range run.Tasks {
		if err := ctx.Err(); err != nil {
			return err
		}
		if task == nil {
			return fmt.Errorf("Jobs run contains an unreadable task")
		}
		for _, attempt := range task.Attempts {
			if attempt == nil || attempt.ID == "" || attempt.AdmissionPending != nil || !terminalAttempt(attempt.State) {
				return fmt.Errorf("Jobs task %s has an unfinished or unverified attempt", task.ID)
			}
			if attempt.WorkOriginID == "" {
				if !attempt.AdmissionAborted {
					return fmt.Errorf("Jobs attempt %s has no verified child origin", attempt.ID)
				}
				continue
			}
			if err := use.retain(s.homes.Jobs); err != nil {
				return fmt.Errorf("read result owner for Jobs attempt %s: %w", attempt.ID, err)
			}
			child, _, err := s.homes.Jobs.ReadRetained(string(attempt.WorkOriginID))
			if err != nil {
				return fmt.Errorf("read result owner for Jobs attempt %s: %w", attempt.ID, err)
			}
			if child.Kind != "child" {
				return fmt.Errorf("Jobs attempt %s does not name a child assignment", attempt.ID)
			}
			if err := s.conversations.VerifyChildJobDeletion(ctx, child); err != nil {
				return fmt.Errorf("Jobs attempt %s: %w", attempt.ID, err)
			}
		}
	}
	return nil
}
