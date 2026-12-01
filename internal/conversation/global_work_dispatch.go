package conversation

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// allAgentWorkReader is the message owner's host-wide read of every operation
// it is running or holding, for every agent, in one walk of its registry.
type allAgentWorkReader interface {
	ReadAllAgentWork(context.Context) (seam.AgentActivitySnapshot, error)
}

type globalWorkActivity struct {
	snapshot  seam.AgentActivitySnapshot
	available bool
	issues    []seam.GlobalWorkIssue
	checked   map[string]bool
}

func (s *Store) readGlobalWorkActivity(ctx context.Context) globalWorkActivity {
	activity := globalWorkActivity{checked: map[string]bool{"agent_activity": true}}
	reader, ok := s.activityReader.(allAgentWorkReader)
	if s.activityReader == nil || !ok {
		activity.issues = append(activity.issues, seam.GlobalWorkIssue{Reader: "agent_activity", Cause: "activity reader is not installed"})
		return activity
	}
	snapshot, err := reader.ReadAllAgentWork(ctx)
	if err != nil {
		activity.issues = append(activity.issues, seam.GlobalWorkIssue{Reader: "agent_activity", Cause: safeDependencyCause(err)})
		return activity
	}
	if !snapshot.Available || snapshot.Closing {
		activity.issues = append(activity.issues, seam.GlobalWorkIssue{Reader: "agent_activity", Cause: fmt.Sprintf("snapshot unavailable (available=%t closing=%t)", snapshot.Available, snapshot.Closing), Closing: snapshot.Closing})
		return activity
	}
	activity.snapshot, activity.available = snapshot, true
	return activity
}

// observeActivity counts the operations the message owner reported: queued,
// running and cancelling turns are running work, operator waits are holds.
func observeActivity(activity globalWorkActivity) (running, holds, unobserved int, operations []seam.ActiveWorkItem) {
	operations = make([]seam.ActiveWorkItem, 0, len(activity.snapshot.Operations))
	if !activity.available {
		return 0, 0, 0, operations
	}
	for _, item := range activity.snapshot.Operations {
		switch item.State {
		case seam.ActiveWorkOperatorWait:
			holds++
			operations = append(operations, item)
		case seam.ActiveWorkQueued, seam.ActiveWorkRunning, seam.ActiveWorkCancelling:
			running++
			operations = append(operations, item)
		default:
			unobserved++
		}
	}
	return running, holds, unobserved, operations
}

// readDAGHolds counts held Jobs runs in the jobs home's in-process index. No
// job is copied and no file is read.
func (s *Store) readDAGHolds() (int, *seam.GlobalWorkIssue) {
	if s.homes == nil || s.homes.Jobs == nil {
		return 0, &seam.GlobalWorkIssue{Reader: "dag_holds", Cause: "jobs home is not installed"}
	}
	holds, err := s.homes.Jobs.CountActive("dag", jobfiles.StateHeld)
	if err != nil {
		return 0, &seam.GlobalWorkIssue{Reader: "dag_holds", Cause: safeDependencyCause(err)}
	}
	return holds, nil
}
