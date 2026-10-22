package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/jeffpierce/gormlin/internal/ledger"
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
	activity := globalWorkActivity{snapshots: make(map[seam.OpaqueID]seam.AgentActivitySnapshot), failed: make(map[seam.OpaqueID]bool)}
	if s.activityReader == nil {
		for _, agent := range agents {
			activity.failed[agent] = true
		}
		return activity
	}
	for _, agent := range agents {
		snapshot, err := s.activityReader.ReadAgentWork(ctx, agent)
		if err != nil {
			activity.failed[agent] = true
			continue
		}
		activity.snapshots[agent] = snapshot
	}
	return activity
}

func (s *Store) readGlobalWorkCandidates(ctx context.Context) ([]globalWorkCandidate, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	rows, err := tx.Query(ctx, `SELECT d.operation_id,d.state,d.origin_json,d.conversation_id,
		c.standing_agent_id
		FROM dispatch_intents d JOIN conversations c ON c.conversation_id=d.conversation_id
		WHERE d.active=1 ORDER BY d.accepted_at,d.operation_id LIMIT ?`, maxGlobalWorkCandidates+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]globalWorkCandidate, 0, maxGlobalWorkCandidates)
	seen := make(map[seam.OpaqueID]struct{})
	for rows.Next() {
		var id, state, raw, conversation, agent string
		if err := rows.Scan(&id, &state, &raw, &conversation, &agent); err != nil {
			return nil, err
		}
		if len(out) == maxGlobalWorkCandidates {
			return nil, fmt.Errorf("global work candidate read exceeded bound %d", maxGlobalWorkCandidates)
		}
		var origin struct {
			Endpoint seam.SurfaceEndpoint `json:"endpoint"`
		}
		if err := json.Unmarshal([]byte(raw), &origin); err != nil {
			return nil, fmt.Errorf("global work operation %s has invalid origin: %w", id, err)
		}
		operation := seam.OpaqueID(id)
		endpoint, err := globalWorkExecutorEndpoint(ctx, tx, operation, origin.Endpoint)
		if err != nil {
			return nil, fmt.Errorf("global work operation %s executor qualification failed: %w", id, err)
		}
		candidate := globalWorkCandidate{
			operation: operation, conversation: seam.OpaqueID(conversation),
			agent: seam.OpaqueID(agent), state: state, endpoint: endpoint,
		}
		seen[candidate.operation] = struct{}{}
		out = append(out, candidate)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	rows, err = tx.Query(ctx, `SELECT o.operation_id,o.state,o.conversation_id,c.standing_agent_id
		FROM operations o JOIN conversations c ON c.conversation_id=o.conversation_id
		WHERE o.state IN('pending','accepted','cancelling','held','uncertain')
		  AND NOT EXISTS (SELECT 1 FROM dispatch_intents d WHERE d.operation_id=o.operation_id AND d.active=1)
		ORDER BY o.accepted_at,o.operation_id LIMIT ?`, maxGlobalWorkCandidates+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, state, conversation, agent string
		if err := rows.Scan(&id, &state, &conversation, &agent); err != nil {
			return nil, err
		}
		if len(out) == maxGlobalWorkCandidates {
			return nil, fmt.Errorf("global work compatibility read exceeded bound %d", maxGlobalWorkCandidates)
		}
		operation := seam.OpaqueID(id)
		if _, ok := seen[operation]; ok {
			continue
		}
		seen[operation] = struct{}{}
		out = append(out, globalWorkCandidate{operation: operation, state: state, conversation: seam.OpaqueID(conversation), agent: seam.OpaqueID(agent)})
	}
	return out, rows.Err()
}

// globalWorkExecutorEndpoint uses the durable cold-owner claim only for local
// activity matching. The accepted origin remains immutable and is never
// rewritten into the candidate's provenance.
func globalWorkExecutorEndpoint(ctx context.Context, q *ledger.ReadTx, operation seam.OpaqueID, origin seam.SurfaceEndpoint) (seam.SurfaceEndpoint, error) {
	claimed, exists, err := policyExecutionEndpointTx(ctx, q, operation)
	if err != nil {
		return seam.SurfaceEndpoint{}, err
	}
	if !exists {
		return origin, nil // Explicit legacy schema or initial unclaimed executor.
	}
	if !validPolicyExecutorEndpoint(origin) || claimed.PrincipalID != origin.PrincipalID {
		return seam.SurfaceEndpoint{}, policyParkMalformed("global_work_executor_provenance_mismatch", nil)
	}
	// A closed endpoint is still valid provenance for a liveness observation:
	// observeDispatch will fail to match it to the current executor and report
	// uncertainty. Admission/effect paths separately require an open endpoint.
	if _, err := endpointStateTx(ctx, q, claimed); err != nil {
		return seam.SurfaceEndpoint{}, err
	}
	return claimed, nil
}

func (s *Store) observeDispatch(candidates []globalWorkCandidate, activity globalWorkActivity) (running, holds, uncertain int, operations []seam.ActiveWorkItem) {
	operations = make([]seam.ActiveWorkItem, 0, len(candidates))
	if len(candidates) == 0 {
		return 0, 0, 0, operations
	}
	if s.currentEndpoint == nil {
		return 0, 0, len(candidates), operations
	}
	for _, candidate := range candidates {
		if candidate.endpoint.EndpointID == "" || candidate.endpoint != *s.currentEndpoint || activity.failed[candidate.agent] {
			uncertain++
			continue
		}
		snapshot, ok := activity.snapshots[candidate.agent]
		if !ok || !snapshot.Available || snapshot.Closing {
			uncertain++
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
				uncertain++
			}
			break
		}
		if !found {
			// A retained dispatch without a current activity item is unresolved.
			uncertain++
		}
	}
	return running, holds, uncertain, operations
}

func (s *Store) readIndependentDAGHolds(ctx context.Context) (int, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Close()
	var holds int
	err = tx.QueryRow(ctx, `SELECT COALESCE(SUM(CASE WHEN t.state='held'
		AND NOT EXISTS (SELECT 1 FROM operations o WHERE o.operation_id=a.operation_id
			AND o.state IN('pending','accepted','cancelling','held','uncertain'))
		AND NOT EXISTS (SELECT 1 FROM dispatch_intents d WHERE d.operation_id=a.operation_id AND d.active=1)
		THEN 1 ELSE 0 END),0)
		FROM dag_tasks t LEFT JOIN dag_attempts a ON a.attempt_id=t.current_attempt_id`).Scan(&holds)
	return holds, err
}

var _ interface {
	Query(context.Context, string, ...any) (*sql.Rows, error)
} = (*ledger.ReadTx)(nil)
