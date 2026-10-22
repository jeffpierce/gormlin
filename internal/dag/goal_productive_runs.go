package dag

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadGoalDAGRuns observes every canonical Jobs submission whose immutable
// caller operation has a selected snapshot for this Goal and recorded target
// chain. There is intentionally no page limit: omission could continue early.
func (s *Store) ReadGoalDAGRuns(ctx context.Context, q seam.GoalDAGRunQuery) ([]seam.GoalDAGRunObservation, error) {
	if s == nil || s.ledger == nil || q.GoalID == "" || q.PrincipalID == "" || q.StandingAgentID == "" || len(q.TargetConversationIDs) == 0 {
		return nil, invalid("goal_runs_scope", "The exact selected Goal and recorded target chain are required.")
	}
	allowed := make(map[string]struct{}, len(q.TargetConversationIDs))
	for _, id := range q.TargetConversationIDs {
		if id == "" {
			return nil, invalid("goal_runs_scope", "The recorded Goal target chain contains an empty conversation.")
		}
		allowed[string(id)] = struct{}{}
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	rows, err := tx.Query(ctx, `SELECT r.run_id,r.principal_id,r.parent_conversation_id,r.parent_standing_agent_id,
		COALESCE(r.caller_operation_id,''),COALESCE(r.caller_tool_call_id,''),COALESCE(r.caller_request_digest,''),r.state,r.revision,r.created_at,
		s.operation_id,s.goal_revision,s.conversation_id,s.work_role,COALESCE(s.parent_operation_id,''),COALESCE(s.work_origin_id,''),
		COALESCE(c.work_origin_id,''),COALESCE(p.goal_id,''),COALESCE(p.goal_revision,0),COALESCE(p.principal_id,''),
		COALESCE(p.standing_agent_id,''),COALESCE(p.work_role,'')
		FROM dag_runs r JOIN goal_operation_snapshots s ON s.operation_id=r.caller_operation_id
		LEFT JOIN goal_child_origins c ON c.work_origin_id=s.work_origin_id AND c.goal_id=s.goal_id
			AND c.goal_revision=s.goal_revision AND c.parent_operation_id=s.parent_operation_id
		LEFT JOIN goal_operation_snapshots p ON p.operation_id=s.parent_operation_id
		WHERE s.goal_id=? AND s.principal_id=? AND s.standing_agent_id=? AND s.work_role IN('primary','delegated')
		ORDER BY r.created_at,r.run_id`, string(q.GoalID), string(q.PrincipalID), string(q.StandingAgentID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []seam.GoalDAGRunObservation
	for rows.Next() {
		var run, principal, conversation, standing, caller, call, digest, state, created string
		var snapshotOperation, snapshotConversation, role, parentOperation, workOrigin, linkedOrigin, parentGoal, parentPrincipal, parentStanding, parentRole string
		var revision int64
		var goalRevision, parentGoalRevision uint64
		if err = rows.Scan(&run, &principal, &conversation, &standing, &caller, &call, &digest, &state, &revision, &created,
			&snapshotOperation, &goalRevision, &snapshotConversation, &role, &parentOperation, &workOrigin, &linkedOrigin,
			&parentGoal, &parentGoalRevision, &parentPrincipal, &parentStanding, &parentRole); err != nil {
			return nil, err
		}
		switch role {
		case "primary":
			if _, inChain := allowed[snapshotConversation]; !inChain {
				continue
			}
		case "delegated":
			// A delegated caller's own conversation is outside the Goal owner's
			// primary target chain. Its exact child-origin row and selected parent
			// snapshot are the authoritative link back to that Goal instead.
			if parentOperation == "" || workOrigin == "" || linkedOrigin != workOrigin ||
				parentGoal != string(q.GoalID) || parentGoalRevision != goalRevision ||
				parentPrincipal != string(q.PrincipalID) || parentStanding != string(q.StandingAgentID) ||
				(parentRole != "primary" && parentRole != "delegated") {
				return nil, invalid("goal_runs_delegated_lineage", "A delegated Jobs caller lacks its exact selected Goal parent and child-origin link.")
			}
		default:
			continue
		}
		if run == "" || caller == "" || caller != snapshotOperation || principal != string(q.PrincipalID) ||
			conversation != snapshotConversation || call == "" || !validGoalRequestDigest(digest) || state == "" || revision < 1 || goalRevision == 0 {
			return nil, invalid("goal_runs_provenance", "A Jobs run for this accepted caller has inconsistent immutable provenance.")
		}
		actor, actorErr := s.acceptedDAGCallerActor(ctx, tx, seam.OpaqueID(caller), call, q.PrincipalID)
		if actorErr != nil {
			return nil, actorErr
		}
		accepted, callerErr := s.conversations.ReadAcceptedToolCaller(ctx, actor)
		if callerErr != nil || accepted.OperationID != seam.OpaqueID(caller) || accepted.State != seam.AcceptanceAccepted ||
			accepted.ConversationID != seam.OpaqueID(conversation) || accepted.StandingAgentID != seam.OpaqueID(standing) {
			return nil, invalid("goal_runs_caller", "The accepted Jobs caller does not match its canonical parent coordinates.")
		}
		stamp, parseErr := time.Parse(time.RFC3339Nano, created)
		if parseErr != nil {
			return nil, invalid("goal_runs_created_at", "A Jobs run for this accepted caller has an invalid creation time.")
		}
		if terminalGoalDAGRun(state) {
			continue
		}
		out = append(out, seam.GoalDAGRunObservation{RunID: seam.OpaqueID(run), CallerOperationID: seam.OpaqueID(caller),
			CallerToolCallID: seam.OpaqueID(call), CallerRequestDigest: digest, PrincipalID: seam.OpaqueID(principal),
			ParentConversationID: seam.OpaqueID(conversation), CallerStandingAgentID: seam.OpaqueID(standing), GoalOwnerStandingAgentID: q.StandingAgentID,
			State: state, Revision: revision, CreatedAt: stamp.UTC(), GoalID: q.GoalID, GoalRevision: goalRevision})
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func validGoalRequestDigest(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size
}

func terminalGoalDAGRun(state string) bool {
	switch state {
	case "completed", "failed", "cancelled", "interrupted":
		return true
	default:
		return false
	}
}

var _ seam.GoalDAGRunReader = (*Store)(nil)
