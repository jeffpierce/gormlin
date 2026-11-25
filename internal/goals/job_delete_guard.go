package goals

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// VerifyJobDeletion refuses to erase a goal whose child or continuation still
// needs its saved goal authority. It does not create a new durable ledger.
func VerifyJobDeletion(ctx context.Context, job jobfiles.Job) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if job.Kind != KindGoal {
		return fmt.Errorf("job is not a goal")
	}
	g, err := decodeProcessGoal(job)
	if err != nil {
		return fmt.Errorf("read goal state: %w", err)
	}
	if g.body.PrincipalID == "" || g.body.StandingAgentID == "" || g.body.Original.ConversationID == "" || job.Owner.ConversationID != string(g.body.Original.ConversationID) || job.Owner.StandingAgentID != string(g.body.StandingAgentID) {
		return fmt.Errorf("goal ownership is incomplete or inconsistent")
	}
	if g.body.State != seam.GoalCompleted && g.body.State != seam.GoalStopped {
		return fmt.Errorf("goal is not in a completed or stopped state")
	}
	if job.State != jobState(g.body.State) {
		return fmt.Errorf("goal state differs from its retained job envelope")
	}
	if outstandingChildCount(g) != 0 {
		return fmt.Errorf("goal still has outstanding child work")
	}
	for _, child := range g.body.Children {
		switch child.State {
		case "completed", "failed", "canceled", "interrupted", "settled":
		default:
			return fmt.Errorf("goal child %s has an unverified disposition", child.WorkOriginID)
		}
	}
	for i, d := range g.body.Decisions {
		if d.Admission != nil {
			if d.DecisionID == "" || d.Admission.GoalID != g.id() || d.Admission.DecisionID != d.DecisionID || d.Admission.OperationID == "" || d.Admission.InboxItemID == "" || d.Admission.ReceiptID == "" {
				return fmt.Errorf("goal continuation %s has incomplete or inconsistent admission evidence", d.DecisionID)
			}
			finished := false
			// Later means appended after it, not stamped later: the clock can step back.
			for _, later := range g.body.Decisions[i+1:] {
				if later.BoundaryOperationID == d.Admission.OperationID {
					finished = true
					break
				}
			}
			if !finished {
				return fmt.Errorf("goal continuation %s has no retained completion boundary; keep or archive this goal", d.DecisionID)
			}
		}
		if d.Outcome == seam.GoalBoundaryContinueReady && d.ContinuationCommand != "" && d.Admission == nil && !hasSupersededRecovery(g, d.DecisionID) && !hasLaterLifecycleCommand(g, d.GoalRevision) {
			return fmt.Errorf("goal continuation %s has no confirmed disposition", d.DecisionID)
		}
	}
	return nil
}

// VerifyCommandJobDisposition checks every retained goal, not a paged display
// list, before deleting a command job that may be its child work. Its caller
// must hold a jobfiles deletion verification across this scan and commit.
func VerifyCommandJobDisposition(ctx context.Context, files *jobfiles.Store, job jobfiles.Job) error {
	if files == nil {
		return fmt.Errorf("goal result ownership is unavailable")
	}
	var body struct {
		Record seam.JobRecord `json:"record"`
	}
	if err := json.Unmarshal(job.Body, &body); err != nil || string(body.Record.JobID) != job.ID || body.Record.JobAttemptID == "" {
		return fmt.Errorf("command job identity cannot be checked against goal work: %v", err)
	}
	if idx, ok := ctx.Value(commandChildrenKey{}).(CommandChildren); ok {
		// The caller read every retained goal once, outside any lock (BuildCommandChildren).
		child, held := idx[job.ID]
		switch {
		case !held:
			return nil
		case child.JobAttemptID != body.Record.JobAttemptID:
			return fmt.Errorf("goal %s has conflicting command-job ownership", child.GoalID)
		}
		return fmt.Errorf("goal %s retains this command job as child work; its continuation disposition is not yet verified, so keep or archive the job", child.GoalID)
	}
	retained, err := files.ListRetainedStrict(KindGoal)
	if err != nil {
		return fmt.Errorf("read retained goal work: %w", err)
	}
	for _, retainedGoal := range retained {
		if err := ctx.Err(); err != nil {
			return err
		}
		g, err := decodeProcessGoal(retainedGoal)
		if err != nil {
			return fmt.Errorf("read goal %s: %w", retainedGoal.ID, err)
		}
		for _, child := range g.body.Children {
			if child.WorkOriginID != body.Record.JobID {
				continue
			}
			if child.Kind != childKindJob || child.JobAttemptID != body.Record.JobAttemptID {
				return fmt.Errorf("goal %s has conflicting command-job ownership", retainedGoal.ID)
			}
			// Recording a terminal child and admitting its continuation are
			// separate effects. A terminal row alone cannot prove the latter.
			return fmt.Errorf("goal %s retains this command job as child work; its continuation disposition is not yet verified, so keep or archive the job", retainedGoal.ID)
		}
	}
	return nil
}
