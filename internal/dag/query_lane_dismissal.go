package dag

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"slices"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type laneActivityPart struct {
	taskID, taskState, attemptID, attemptState string
}

// Each task belongs to one lane. Group once so resolving many agents never
// scans or reserves space for the entire run once per agent.
func (s *Store) runAgents(ctx context.Context, run *seam.DAGRunSnapshot, revision uint64) ([]seam.DAGAgentSummary, error) {
	if run == nil {
		return []seam.DAGAgentSummary{}, nil
	}
	lanes := map[seam.OpaqueID][]*seam.DAGTaskSnapshot{run.Parent.StandingAgentID: nil}
	for i := range run.Tasks {
		task := &run.Tasks[i]
		id := task.Spec.StandingAgentID
		lanes[id] = append(lanes[id], task)
	}
	delete(lanes, "")
	s.log.DebugContext(ctx, "DAG run agent projection selected", "module", "dag", "run_id", run.RunID,
		"tasks", len(run.Tasks), "distinct_agents", len(lanes), "config_revision", revision)
	rows := make([]seam.DAGAgentSummary, 0, len(lanes))
	for batch := range slices.Chunk(slices.Sorted(maps.Keys(lanes)), seam.DAGAgentBatchSize) {
		group := make([]seam.DAGAgentSummary, len(batch))
		for i, id := range batch {
			meta, err := s.laneDismissal(ctx, run.Parent, id, lanes[id])
			if err != nil {
				s.log.Warn("DAG run read refused: lane activity unreadable", "module", "dag", "receipt", true, "run_id", run.RunID,
					"standing_agent_id", id, "parent_conversation_id", run.Parent.ConversationID, "cause", diagnosticCause(err))
				return nil, err
			}
			group[i] = seam.DAGAgentSummary{StandingAgentID: id, Dismissal: meta}
		}
		hydrated, err := s.configuration.HydrateDAGAgents(ctx, revision, group)
		if err != nil {
			return nil, err
		}
		rows = append(rows, hydrated...)
	}
	return rows, nil
}

func (s *Store) laneDismissal(ctx context.Context, parent seam.ConversationCoordinate, id seam.OpaqueID, tasks []*seam.DAGTaskSnapshot) (*seam.DAGLaneDismissal, error) {
	coordinates := make([]seam.ConversationCoordinate, 0, len(tasks)+1)
	if parent.StandingAgentID == id {
		coordinates = append(coordinates, parent)
	}
	parts := make([]laneActivityPart, 0, len(tasks))
	allowed := true
	for _, task := range tasks {
		part := laneActivityPart{taskID: string(task.TaskID), taskState: string(task.State), attemptID: string(task.CurrentAttemptID)}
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
		part.attemptState = string(current.State)
		// A task cancelled while held keeps its attempt's held result; nothing runs for it.
		heldThenCancelled := current.State == "held" && task.State == "cancelled"
		if current.State != "completed" && current.State != "failed" && current.State != "cancelled" && !heldThenCancelled {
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
	activity, err := s.conversations.ReadBoardLaneActivity(ctx, coordinates)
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
	return &seam.DAGLaneDismissal{Allowed: activity.Allowed, Reason: seam.DAGLaneDismissalReason(activity.Reason), ActivityToken: activity.ActivityToken}, nil
}
