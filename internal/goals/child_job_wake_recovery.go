package goals

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ChildJobWakeCandidate is the durable wake disposition for one exact job.
// A missing JobWake on a legacy child is deliberately never synthesized.
type ChildJobWakeCandidate struct {
	GoalID       seam.OpaqueID
	PrincipalID  seam.OpaqueID
	Job          seam.JobTarget
	GoalRevision uint64
	State        string
	Phase        string
	Decision     *seam.GoalContinuationDecision
}

func (s *Store) PendingChildJobWakes(ctx context.Context) ([]ChildJobWakeCandidate, error) {
	// This reads retained envelopes through jobfiles' placement lock and does
	// not touch process-local goal state. Take no goal lock so a jobfiles state
	// callback can inspect its just-committed wake without reentering a writer.
	files, err := s.jobs()
	if err != nil || files == nil {
		return nil, fmt.Errorf("goal child wake recovery jobs authority unavailable: %v", err)
	}
	all, err := files.ListRetainedStrict(KindGoal)
	if err != nil {
		return nil, err
	}
	var out []ChildJobWakeCandidate
	for _, entry := range all {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		retained, archived, err := files.ReadRetained(entry.ID)
		if err != nil {
			return nil, fmt.Errorf("goal child wake recovery read %s: %w", entry.ID, err)
		}
		if archived {
			continue
		}
		g, err := s.decode(retained, true)
		if err != nil {
			return nil, fmt.Errorf("goal child wake recovery decode %s: %w", entry.ID, err)
		}
		for _, c := range g.body.Children {
			if c.Kind != childKindJob || c.JobWake == nil {
				continue
			}
			switch c.JobWake.State {
			case "pending", "started", "finished", "not_required":
			default:
				return nil, fmt.Errorf("goal %s child job %s has an unknown wake disposition %q", g.id(), c.WorkOriginID, c.JobWake.State)
			}
			if c.WorkOriginID == "" || c.JobAttemptID == "" || c.JobWake.GoalRevision == 0 || g.body.PrincipalID == "" {
				return nil, fmt.Errorf("goal %s has an incomplete child job wake identity", g.id())
			}
			if c.JobWake.State == "not_required" {
				continue
			}
			candidate := ChildJobWakeCandidate{GoalID: g.id(), PrincipalID: g.body.PrincipalID,
				Job: seam.JobTarget{JobID: c.WorkOriginID, JobAttemptID: c.JobAttemptID}, GoalRevision: c.JobWake.GoalRevision, State: c.State, Phase: c.JobWake.State}
			for _, decision := range g.body.Decisions {
				if decision.BoundaryCommandID != c.WorkOriginID {
					continue
				}
				if candidate.Decision != nil {
					return nil, fmt.Errorf("goal %s has conflicting child wake decisions for job %s", g.id(), c.WorkOriginID)
				}
				d := decision
				candidate.Decision = &d
			}
			if c.JobWake.State == "finished" {
				if candidate.Decision == nil {
					return nil, fmt.Errorf("goal %s child job %s has a finished wake without a boundary decision", g.id(), c.WorkOriginID)
				}
				if candidate.Decision.Outcome != seam.GoalBoundaryContinueReady || candidate.Decision.Admission != nil {
					continue
				}
			}
			out = append(out, candidate)
		}
	}
	return out, nil
}

// StartChildJobWake persists the attempt before any callback can create a
// boundary or wake. A started attempt with no boundary may be retried only
// while the caller serializes the exact job and checks this method again.
func (s *Store) StartChildJobWake(ctx context.Context, goalID seam.OpaqueID, target seam.JobTarget) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	defer s.lockGoal(goalID, "start_child_job_wake")()
	g, err := s.load(goalID)
	if err != nil {
		return err
	}
	for i := range g.body.Children {
		c := &g.body.Children[i]
		if c.WorkOriginID != target.JobID {
			continue
		}
		if c.Kind != childKindJob || c.JobAttemptID != target.JobAttemptID || c.JobWake == nil {
			return fmt.Errorf("goal child wake identity or disposition unavailable")
		}
		if c.JobWake.State != "pending" && c.JobWake.State != "started" {
			return fmt.Errorf("goal child wake is %s", c.JobWake.State)
		}
		if g.body.State != seam.GoalActive || g.revision() != c.JobWake.GoalRevision {
			return fmt.Errorf("goal child wake lifecycle changed; inspect the saved goal before retrying")
		}
		for _, d := range g.body.Decisions {
			if d.BoundaryCommandID == target.JobID {
				return fmt.Errorf("goal child wake already has a boundary decision; inspect its exact delivery")
			}
		}
		wake, _ := childJobWake(g)
		if !wake {
			return fmt.Errorf("goal no longer waits at this child boundary; inspect before retrying")
		}
		if c.JobWake.State == "started" {
			return nil
		}
		c.JobWake.State = "started"
		return s.save(g)
	}
	return fmt.Errorf("goal child wake job is unavailable")
}

func (s *Store) FinishChildJobWake(ctx context.Context, goalID seam.OpaqueID, target seam.JobTarget) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	err := s.mutate(goalID, func(g *goal) error {
		for i := range g.body.Children {
			c := &g.body.Children[i]
			if c.WorkOriginID != target.JobID {
				continue
			}
			if c.Kind != childKindJob || c.JobAttemptID != target.JobAttemptID || c.JobWake == nil || (c.JobWake.State != "started" && c.JobWake.State != "finished") {
				return fmt.Errorf("goal child wake completion identity changed")
			}
			if c.JobWake.State == "finished" {
				return errNothingToSave
			}
			c.JobWake.State = "finished"
			return nil
		}
		return fmt.Errorf("goal child wake job is unavailable")
	})
	if err == errNothingToSave {
		return nil
	}
	return err
}

// RestoreChildJobWakeBinding joins only the exact prepared wake to the saved
// child decision; the conversation owner rechecks its claim under its lock.
func (s *Store) RestoreChildJobWakeBinding(ctx context.Context, candidate ChildJobWakeCandidate, decisionID, itemID, commandID seam.OpaqueID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if decisionID == "" || itemID == "" || commandID == "" {
		return fmt.Errorf("goal child wake recovery requires exact decision, item and command")
	}
	defer s.lockGoal(candidate.GoalID, "restore_child_job_wake_binding")()
	g, err := s.load(candidate.GoalID)
	if err != nil {
		return err
	}
	if g.body.PrincipalID != candidate.PrincipalID || g.body.State != seam.GoalActive || g.revision() != candidate.GoalRevision {
		return fmt.Errorf("goal child wake recovery lifecycle changed")
	}
	var child *childRecord
	for i := range g.body.Children {
		if g.body.Children[i].WorkOriginID == candidate.Job.JobID {
			child = &g.body.Children[i]
			break
		}
	}
	if child == nil || child.Kind != childKindJob || child.JobAttemptID != candidate.Job.JobAttemptID || child.JobWake == nil || (child.JobWake.State != "started" && child.JobWake.State != "finished") || child.JobWake.GoalRevision != candidate.GoalRevision {
		return fmt.Errorf("goal child wake recovery child identity changed")
	}
	if len(g.body.Decisions) == 0 {
		return fmt.Errorf("goal child wake recovery decision unavailable")
	}
	d := &g.body.Decisions[len(g.body.Decisions)-1]
	if d.DecisionID != decisionID || d.GoalID != candidate.GoalID || d.GoalRevision != candidate.GoalRevision || d.BoundaryCommandID != candidate.Job.JobID || d.ContinuationCommand != commandID || d.Outcome != seam.GoalBoundaryContinueReady || d.Admission != nil {
		return fmt.Errorf("goal child wake recovery decision changed or was admitted")
	}
	binding := seam.GoalContinuationInboxBinding{GoalID: candidate.GoalID, DecisionID: decisionID, InboxItemID: itemID}
	if d.InboxBinding != nil && *d.InboxBinding != binding {
		return fmt.Errorf("goal child wake recovery binding changed")
	}
	if old, ok := s.ops.binding(itemID); ok && (old.GoalID != candidate.GoalID || old.DecisionID != decisionID) {
		return fmt.Errorf("goal child wake recovery item belongs to another decision")
	}
	if d.InboxBinding == nil {
		d.InboxBinding = &binding
		if err := s.save(g); err != nil {
			return err
		}
	}
	s.ops.putBinding(inboxBinding{GoalID: candidate.GoalID, DecisionID: decisionID, GoalRevision: d.GoalRevision, Command: commandID, InboxItemID: itemID, CreatedAt: time.Now().UTC()})
	return nil
}
