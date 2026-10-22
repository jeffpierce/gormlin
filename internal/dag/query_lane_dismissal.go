package dag

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"sort"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type laneActivityPart struct {
	taskID, taskState, attemptID, attemptState string
}

func (s *Store) laneDismissal(ctx context.Context, tx *ledger.ReadTx, principal seam.OpaqueID, run *seam.DAGRunSnapshot, agent seam.DAGAgentSummary) (*seam.DAGLaneDismissal, error) {
	coordinates := make([]seam.ConversationCoordinate, 0, len(run.Tasks)+1)
	if run.Parent.StandingAgentID == agent.StandingAgentID {
		coordinates = append(coordinates, run.Parent)
	}
	parts := make([]laneActivityPart, 0, len(run.Tasks))
	allowed := true
	for _, task := range run.Tasks {
		if task.Spec.StandingAgentID != agent.StandingAgentID {
			continue
		}
		part := laneActivityPart{taskID: string(task.TaskID), taskState: task.State, attemptID: string(task.CurrentAttemptID)}
		for _, attempt := range task.Attempts {
			if attempt.Child.ConversationID != "" {
				coordinates = append(coordinates, attempt.Child)
			}
		}
		if task.State != "completed" && task.State != "failed" && task.State != "cancelled" {
			allowed = false
		}
		if task.CurrentAttemptID == "" {
			parts = append(parts, part)
			continue
		}
		var current *seam.DAGAttemptSnapshot
		for i := range task.Attempts {
			if task.Attempts[i].AttemptID == task.CurrentAttemptID {
				current = &task.Attempts[i]
				break
			}
		}
		if current == nil {
			allowed = false
			continue
		}
		part.attemptState = current.State
		if current.State != "completed" && current.State != "failed" && current.State != "cancelled" {
			allowed = false
		}
		parts = append(parts, part)
	}
	sort.Slice(parts, func(i, j int) bool {
		if parts[i].taskID != parts[j].taskID {
			return parts[i].taskID < parts[j].taskID
		}
		return parts[i].attemptID < parts[j].attemptID
	})
	activity, err := s.conversations.ReadBoardLaneActivityTx(ctx, tx, principal, agent.StandingAgentID, coordinates)
	if err != nil {
		return nil, err
	}
	if !allowed {
		activity.Allowed = false
		activity.Reason = "work_unsettled"
	}
	h := sha256.New()
	for _, part := range parts {
		_, _ = h.Write([]byte(part.taskID))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(part.taskState))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(part.attemptID))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(part.attemptState))
		_, _ = h.Write([]byte{0})
	}
	_, _ = h.Write([]byte(activity.ActivityToken))
	activity.ActivityToken = hex.EncodeToString(h.Sum(nil))
	return &seam.DAGLaneDismissal{Allowed: activity.Allowed, Reason: activity.Reason, ActivityToken: activity.ActivityToken}, nil
}
