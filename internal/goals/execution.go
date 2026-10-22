package goals

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) CaptureGoalExecution(ctx context.Context, request seam.GoalExecutionCapture) (seam.GoalExecutionCaptureReply, error) {
	if request.OperationID == "" || request.PrincipalID == "" || request.StandingAgentID == "" || request.ConversationID == "" || (request.WorkRole != "primary" && request.WorkRole != "delegated") {
		return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: exact operation, principal, standing agent, conversation, and work role are required")
	}
	var err error
	request.AmbiguousExplicitGoalIDs, err = canonicalAmbiguousGoalIDs(request.AmbiguousExplicitGoalIDs)
	if err != nil || len(request.AmbiguousExplicitGoalIDs) > 0 && request.ExplicitGoalID != "" {
		return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: ambiguous goal continuations require at least two distinct ids and no singular explicit goal")
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return seam.GoalExecutionCaptureReply{}, err
	}
	defer tx.Rollback()
	if reason, found, e := readExecutionSelection(ctx, tx, request.OperationID); e != nil {
		return seam.GoalExecutionCaptureReply{}, e
	} else if found {
		var principal, standing, conversation, role, explicit, explicitIDsJSON string
		if e = tx.QueryRow(ctx, `SELECT principal_id,standing_agent_id,conversation_id,work_role,explicit_goal_id,explicit_goal_ids_json FROM goal_operation_selections WHERE operation_id=?`, string(request.OperationID)).Scan(&principal, &standing, &conversation, &role, &explicit, &explicitIDsJSON); e != nil {
			return seam.GoalExecutionCaptureReply{}, e
		}
		var explicitIDs []seam.OpaqueID
		if e = json.Unmarshal([]byte(explicitIDsJSON), &explicitIDs); e != nil {
			return seam.GoalExecutionCaptureReply{}, e
		}
		if principal != string(request.PrincipalID) || standing != string(request.StandingAgentID) || conversation != string(request.ConversationID) || role != request.WorkRole || explicit != string(request.ExplicitGoalID) || !sameOpaqueIDs(explicitIDs, request.AmbiguousExplicitGoalIDs) {
			return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: operation already has a different immutable selection")
		}
		if e = validateSelectionLineageReplay(ctx, tx, request); e != nil {
			return seam.GoalExecutionCaptureReply{}, e
		}
		if e = validateDAGSourceReplay(ctx, tx, request); e != nil {
			return seam.GoalExecutionCaptureReply{}, e
		}
		return seam.GoalExecutionCaptureReply{Reason: reason}, nil
	}
	if snapshot, found, e := readExecutionSnapshot(ctx, tx, request.OperationID); e == nil && found {
		standingMatches := snapshot.StandingAgentID == request.StandingAgentID
		if request.WorkRole == "delegated" {
			standingMatches, e = snapshotMatchesGoalOwner(ctx, tx, snapshot)
			if e != nil {
				return seam.GoalExecutionCaptureReply{}, e
			}
		}
		parentOperation, workOrigin := request.InheritedParentOperationID, request.InheritedWorkOriginID
		if request.DAGSource != nil {
			parentOperation, workOrigin = request.DAGSource.CallerOperationID, request.DAGSource.WorkOriginID
		}
		if snapshot.PrincipalID != request.PrincipalID || !standingMatches || snapshot.ConversationID != request.ConversationID || snapshot.WorkRole != request.WorkRole || request.ExplicitGoalID != "" && snapshot.GoalID != request.ExplicitGoalID || len(request.AmbiguousExplicitGoalIDs) > 0 || snapshot.ParentOperationID != parentOperation || snapshot.WorkOriginID != workOrigin {
			return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: operation already has a different immutable goal snapshot")
		}
		if e = validateDAGSourceReplay(ctx, tx, request); e != nil {
			return seam.GoalExecutionCaptureReply{}, e
		}
		return seam.GoalExecutionCaptureReply{Selected: true, Snapshot: snapshot}, nil
	} else if e != nil {
		return seam.GoalExecutionCaptureReply{}, e
	}
	if request.InheritedParentOperationID != "" || request.InheritedWorkOriginID != "" {
		return captureInheritedGoalExecution(ctx, tx, request)
	}
	if request.DAGSource != nil {
		return captureDAGGoalExecution(ctx, tx, s, request)
	}
	if len(request.AmbiguousExplicitGoalIDs) > 0 {
		if err = recordExecutionSelection(ctx, tx, request, "multiple_active_goals"); err != nil {
			return seam.GoalExecutionCaptureReply{}, err
		}
		if err = tx.Commit(); err != nil {
			return seam.GoalExecutionCaptureReply{}, err
		}
		s.logEvent("goal execution selection observed", "operation_id", request.OperationID, "outcome", "multiple_active_goals", "explicit_goal_count", len(request.AmbiguousExplicitGoalIDs))
		return seam.GoalExecutionCaptureReply{Reason: "multiple_active_goals"}, nil
	}
	query := `SELECT goal_id,spec_json,revision,original_target_json FROM goals WHERE principal_id=? AND standing_agent_id=? AND state='active'`
	args := []any{string(request.PrincipalID), string(request.StandingAgentID)}
	if request.ExplicitGoalID != "" {
		query += ` AND goal_id=?`
		args = append(args, string(request.ExplicitGoalID))
	}
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return seam.GoalExecutionCaptureReply{}, err
	}
	type candidate struct {
		id, spec, original string
		revision           uint64
	}
	candidates := []candidate{}
	for rows.Next() {
		var c candidate
		if err = rows.Scan(&c.id, &c.spec, &c.revision, &c.original); err != nil {
			rows.Close()
			return seam.GoalExecutionCaptureReply{}, err
		}
		candidates = append(candidates, c)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return seam.GoalExecutionCaptureReply{}, err
	}
	if err = rows.Close(); err != nil {
		return seam.GoalExecutionCaptureReply{}, err
	}
	matched := []candidate{}
	for _, candidate := range candidates {
		var original seam.ConversationCoordinate
		if err = json.Unmarshal([]byte(candidate.original), &original); err != nil {
			return seam.GoalExecutionCaptureReply{}, err
		}
		resolved, e := s.resolveTarget(ctx, request.PrincipalID, request.StandingAgentID, original)
		if e != nil {
			continue
		}
		if resolved.Current.ConversationID == request.ConversationID {
			matched = append(matched, candidate)
		}
	}
	if len(matched) == 0 {
		reason := "no_active_goal"
		if request.ExplicitGoalID != "" {
			reason = "explicit_goal_not_active_for_this_conversation"
		}
		if err = recordExecutionSelection(ctx, tx, request, reason); err != nil {
			return seam.GoalExecutionCaptureReply{}, err
		}
		if err = tx.Commit(); err != nil {
			return seam.GoalExecutionCaptureReply{}, err
		}
		s.logEvent("goal execution selection observed", "operation_id", request.OperationID, "outcome", reason, "explicit_goal", request.ExplicitGoalID != "")
		return seam.GoalExecutionCaptureReply{Reason: reason}, nil
	}
	if len(matched) > 1 {
		if err = recordExecutionSelection(ctx, tx, request, "multiple_active_goals"); err != nil {
			return seam.GoalExecutionCaptureReply{}, err
		}
		if err = tx.Commit(); err != nil {
			return seam.GoalExecutionCaptureReply{}, err
		}
		s.logEvent("goal execution selection observed", "operation_id", request.OperationID, "outcome", "multiple_active_goals")
		return seam.GoalExecutionCaptureReply{Reason: "multiple_active_goals"}, nil
	}
	selected := matched[0]
	var spec seam.GoalSpec
	if err = json.Unmarshal([]byte(selected.spec), &spec); err != nil {
		return seam.GoalExecutionCaptureReply{}, err
	}
	snapshot := seam.GoalExecutionSnapshot{OperationID: request.OperationID, GoalID: seam.OpaqueID(selected.id), GoalRevision: selected.revision, PrincipalID: request.PrincipalID, StandingAgentID: request.StandingAgentID, ConversationID: request.ConversationID, WorkRole: request.WorkRole, Spec: spec, CapturedAt: time.Now().UTC()}
	if err = readExecutionActivation(ctx, tx, &snapshot); err != nil {
		return seam.GoalExecutionCaptureReply{}, err
	}
	specBytes, _ := json.Marshal(snapshot.Spec)
	stamp := snapshot.CapturedAt.Format(time.RFC3339Nano)
	if _, err = tx.Exec(ctx, `INSERT INTO goal_operation_snapshots(operation_id,goal_id,goal_revision,principal_id,standing_agent_id,conversation_id,work_role,parent_operation_id,work_origin_id,spec_json,captured_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`, string(snapshot.OperationID), string(snapshot.GoalID), snapshot.GoalRevision, string(snapshot.PrincipalID), string(snapshot.StandingAgentID), string(snapshot.ConversationID), snapshot.WorkRole, "", "", string(specBytes), stamp); err != nil {
		return seam.GoalExecutionCaptureReply{}, err
	}
	if err = tx.Commit(); err != nil {
		return seam.GoalExecutionCaptureReply{}, err
	}
	s.logEvent("goal execution snapshot captured", "operation_id", snapshot.OperationID, "goal_id", snapshot.GoalID, "goal_revision", snapshot.GoalRevision, "work_role", snapshot.WorkRole)
	return seam.GoalExecutionCaptureReply{Selected: true, Snapshot: snapshot}, nil
}

func snapshotMatchesGoalOwner(ctx context.Context, tx *ledger.WriteTx, snapshot seam.GoalExecutionSnapshot) (bool, error) {
	var principal, standing string
	err := tx.QueryRow(ctx, `SELECT principal_id,standing_agent_id FROM goals WHERE goal_id=?`, string(snapshot.GoalID)).Scan(&principal, &standing)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return principal == string(snapshot.PrincipalID) && standing == string(snapshot.StandingAgentID), nil
}

func (s *Store) GoalExecutionForOperation(ctx context.Context, operation seam.OpaqueID) (seam.GoalExecutionCaptureReply, error) {
	if operation == "" {
		return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: exact operation id required")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.GoalExecutionCaptureReply{}, err
	}
	defer tx.Close()
	if snapshot, found, e := readExecutionSnapshot(ctx, tx, operation); e != nil {
		return seam.GoalExecutionCaptureReply{}, e
	} else if found {
		return seam.GoalExecutionCaptureReply{Selected: true, Snapshot: snapshot}, nil
	}
	if reason, found, e := readExecutionSelection(ctx, tx, operation); e != nil {
		return seam.GoalExecutionCaptureReply{}, e
	} else if found {
		return seam.GoalExecutionCaptureReply{Reason: reason}, nil
	}
	return seam.GoalExecutionCaptureReply{}, nil
}

type goalSnapshotReader interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}

func readExecutionSnapshot(ctx context.Context, tx goalSnapshotReader, operation seam.OpaqueID) (seam.GoalExecutionSnapshot, bool, error) {
	var snapshot seam.GoalExecutionSnapshot
	var specJSON, stamp string
	err := tx.QueryRow(ctx, `SELECT operation_id,goal_id,goal_revision,principal_id,standing_agent_id,conversation_id,work_role,parent_operation_id,work_origin_id,spec_json,captured_at FROM goal_operation_snapshots WHERE operation_id=?`, string(operation)).Scan(&snapshot.OperationID, &snapshot.GoalID, &snapshot.GoalRevision, &snapshot.PrincipalID, &snapshot.StandingAgentID, &snapshot.ConversationID, &snapshot.WorkRole, &snapshot.ParentOperationID, &snapshot.WorkOriginID, &specJSON, &stamp)
	if err == sql.ErrNoRows {
		return seam.GoalExecutionSnapshot{}, false, nil
	}
	if err != nil {
		return seam.GoalExecutionSnapshot{}, false, err
	}
	if err = json.Unmarshal([]byte(specJSON), &snapshot.Spec); err != nil {
		return seam.GoalExecutionSnapshot{}, false, err
	}
	snapshot.CapturedAt, _ = time.Parse(time.RFC3339Nano, stamp)
	if err = readExecutionActivation(ctx, tx, &snapshot); err != nil {
		return seam.GoalExecutionSnapshot{}, false, err
	}
	return snapshot, true, nil
}

func readExecutionSelection(ctx context.Context, tx goalSnapshotReader, operation seam.OpaqueID) (string, bool, error) {
	var reason string
	err := tx.QueryRow(ctx, `SELECT reason FROM goal_operation_selections WHERE operation_id=?`, string(operation)).Scan(&reason)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return reason, true, nil
}

func recordExecutionSelection(ctx context.Context, tx *ledger.WriteTx, request seam.GoalExecutionCapture, reason string) error {
	ids, err := json.Marshal(request.AmbiguousExplicitGoalIDs)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO goal_operation_selections(operation_id,principal_id,standing_agent_id,conversation_id,work_role,explicit_goal_id,explicit_goal_ids_json,reason,captured_at) VALUES(?,?,?,?,?,?,?,?,?)`, string(request.OperationID), string(request.PrincipalID), string(request.StandingAgentID), string(request.ConversationID), request.WorkRole, string(request.ExplicitGoalID), string(ids), reason, time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

var _ seam.GoalExecutionSnapshotAuthority = (*Store)(nil)
