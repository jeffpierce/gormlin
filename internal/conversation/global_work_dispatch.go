package conversation

import (
	"context"
	"fmt"
	"sort"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxGlobalWorkCandidates = 100

type globalWorkCandidate struct {
	operation, conversation, agent seam.OpaqueID
	state                          string
	endpoint                       seam.SurfaceEndpoint // Current executor, never accepted provenance.
}

type globalWorkActivity struct {
	snapshots map[seam.OpaqueID]seam.AgentActivitySnapshot
	failed    map[seam.OpaqueID]bool
	issues    []seam.GlobalWorkIssue
	checked   map[string]bool
}

// globalWorkAgentIDs projects the exact bounded candidate snapshot into one
// activity read per agent. Sorting preserves the former agent-read order.
func globalWorkAgentIDs(candidates []globalWorkCandidate) []seam.OpaqueID {
	agents := make([]seam.OpaqueID, 0, len(candidates))
	seen := make(map[seam.OpaqueID]struct{}, len(candidates))
	for _, candidate := range candidates {
		if candidate.agent == "" {
			continue
		}
		if _, exists := seen[candidate.agent]; exists {
			continue
		}
		seen[candidate.agent] = struct{}{}
		agents = append(agents, candidate.agent)
	}
	sort.Slice(agents, func(i, j int) bool { return agents[i] < agents[j] })
	return agents
}

func (s *Store) readGlobalWorkActivity(ctx context.Context, agents []seam.OpaqueID) globalWorkActivity {
	activity := globalWorkActivity{snapshots: make(map[seam.OpaqueID]seam.AgentActivitySnapshot), failed: make(map[seam.OpaqueID]bool), checked: make(map[string]bool)}
	if s.activityReader == nil {
		activity.checked["agent_activity"] = true
		activity.issues = append(activity.issues, seam.GlobalWorkIssue{Reader: "agent_activity", Cause: "activity reader is not installed"})
		for _, agent := range agents {
			activity.failed[agent] = true
		}
		return activity
	}
	activity.checked["agent_activity"] = true
	for _, agent := range agents {
		activity.checked["agent_activity:"+string(agent)] = true
		snapshot, err := s.activityReader.ReadAgentWork(ctx, agent)
		if err != nil {
			activity.failed[agent] = true
			activity.issues = append(activity.issues, seam.GlobalWorkIssue{Reader: "agent_activity", AgentID: agent, Cause: safeDependencyCause(err)})
			continue
		}
		if !snapshot.Available || snapshot.Closing || snapshot.Truncated {
			activity.issues = append(activity.issues, seam.GlobalWorkIssue{Reader: "agent_activity", AgentID: agent, Cause: fmt.Sprintf("snapshot unavailable (available=%t closing=%t truncated=%t)", snapshot.Available, snapshot.Closing, snapshot.Truncated)})
		}
		activity.snapshots[agent] = snapshot
	}
	return activity
}

// readGlobalWorkCandidates joins the in-process active dispatches (with the
// executor endpoint each is attributed to) and the operations still pending
// without a dispatch, bounded by maxGlobalWorkCandidates.
func (s *Store) readGlobalWorkCandidates(ctx context.Context) ([]globalWorkCandidate, error) {
	active, err := joinActiveDispatchCandidates(ctx)
	if err != nil {
		return nil, err
	}
	if len(active) > maxGlobalWorkCandidates {
		return nil, fmt.Errorf("global work candidate read exceeded bound %d", maxGlobalWorkCandidates)
	}
	pending, err := joinPendingOperationCandidates(ctx)
	if err != nil {
		return nil, err
	}
	out := append(make([]globalWorkCandidate, 0, len(active)+len(pending)), active...)
	seen := make(map[seam.OpaqueID]struct{}, len(active))
	for _, candidate := range active {
		seen[candidate.operation] = struct{}{}
	}
	for _, candidate := range pending {
		if _, ok := seen[candidate.operation]; ok {
			continue
		}
		if len(out) >= maxGlobalWorkCandidates {
			return nil, fmt.Errorf("global work candidate read exceeded bound %d", maxGlobalWorkCandidates)
		}
		out = append(out, candidate)
	}
	return out, nil
}

func (s *Store) observeDispatch(candidates []globalWorkCandidate, activity globalWorkActivity) (running, holds, unobserved int, operations []seam.ActiveWorkItem) {
	operations = make([]seam.ActiveWorkItem, 0, len(candidates))
	if len(candidates) == 0 {
		return 0, 0, 0, operations
	}
	for _, candidate := range candidates {
		if activity.failed[candidate.agent] {
			unobserved++
			continue
		}
		snapshot, ok := activity.snapshots[candidate.agent]
		if !ok || !snapshot.Available || snapshot.Closing || snapshot.Truncated {
			unobserved++
			continue
		}
		found := false
		for _, item := range snapshot.Operations {
			if item.OperationID != candidate.operation || item.StandingAgentID != candidate.agent || item.ConversationID != candidate.conversation {
				continue
			}
			found = true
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
			break
		}
		if !found {
			// A retained dispatch without a current activity item is unresolved.
			unobserved++
		}
	}
	return running, holds, unobserved, operations
}

// readIndependentDAGHolds counts held DAG runs from their job files.
func (s *Store) readIndependentDAGHolds(_ context.Context) (int, error) {
	jobs, err := s.homes.Jobs.List("dag")
	if err != nil {
		return 0, fmt.Errorf("global work dag-job read: %w", err)
	}
	holds := 0
	for _, job := range jobs {
		if job.State == jobfiles.StateHeld {
			holds++
		}
	}
	return holds, nil
}
