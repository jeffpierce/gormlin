package goals

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func captureDAGGoalExecution(ctx context.Context, tx *ledger.WriteTx, store *Store, request seam.GoalExecutionCapture) (seam.GoalExecutionCaptureReply, error) {
	source := request.DAGSource
	if request.WorkRole != "delegated" || source == nil || source.OperationID != request.OperationID || source.PrincipalID != request.PrincipalID ||
		source.WorkOriginID == "" || source.RunID == "" || source.TaskID == "" || source.AttemptID == "" || source.ParentConversationID == "" || source.ParentStandingAgentID == "" ||
		request.InheritedParentOperationID != "" || request.InheritedWorkOriginID != "" {
		return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: qualified Jobs source is incomplete or conflicts with delegated capture")
	}
	if len(request.AmbiguousExplicitGoalIDs) > 0 {
		return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: Jobs worker cannot merge multiple goal wake selections with inherited caller attribution")
	}
	if source.CallerOperationID == "" {
		if request.ExplicitGoalID != "" {
			return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: explicit goal does not override a GUI Jobs source without a caller")
		}
		if source.CallerToolCallID != "" || source.CallerRequestDigest != "" {
			return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: GUI Jobs source has caller fields")
		}
		if err := recordExecutionSelection(ctx, tx, request, "dag_run_without_agent_caller"); err != nil {
			return seam.GoalExecutionCaptureReply{}, err
		}
		if err := recordDAGGoalSource(ctx, tx, request.OperationID, *source); err != nil {
			return seam.GoalExecutionCaptureReply{}, err
		}
		if err := tx.Commit(); err != nil {
			return seam.GoalExecutionCaptureReply{}, err
		}
		return seam.GoalExecutionCaptureReply{Reason: "dag_run_without_agent_caller"}, nil
	}
	digest, digestErr := hex.DecodeString(source.CallerRequestDigest)
	if source.CallerToolCallID == "" || digestErr != nil || len(digest) != 32 {
		return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: accepted Jobs caller tuple is incomplete")
	}
	parent, found, err := readExecutionSnapshot(ctx, tx, source.CallerOperationID)
	if err != nil {
		return seam.GoalExecutionCaptureReply{}, err
	}
	if found {
		if parent.PrincipalID != request.PrincipalID || parent.ConversationID != source.ParentConversationID {
			return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: Jobs caller snapshot differs from its accepted parent coordinates")
		}
		if request.ExplicitGoalID != "" && request.ExplicitGoalID != parent.GoalID {
			return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: Jobs caller snapshot differs from the explicit goal wake")
		}
		linked, ok, err := store.LinkGoalChildOriginTx(ctx, tx, source.CallerOperationID, source.WorkOriginID)
		if err != nil {
			return seam.GoalExecutionCaptureReply{}, err
		}
		if !ok {
			return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: selected Jobs caller did not link its worker origin")
		}
		linked.OperationID, linked.ConversationID, linked.WorkRole = request.OperationID, request.ConversationID, "delegated"
		linked.ParentOperationID, linked.WorkOriginID, linked.CapturedAt = source.CallerOperationID, source.WorkOriginID, time.Now().UTC()
		if err = insertDAGSnapshot(ctx, tx, linked); err != nil {
			return seam.GoalExecutionCaptureReply{}, err
		}
		if err = recordDAGGoalSource(ctx, tx, request.OperationID, *source); err != nil {
			return seam.GoalExecutionCaptureReply{}, err
		}
		if err = tx.Commit(); err != nil {
			return seam.GoalExecutionCaptureReply{}, err
		}
		return seam.GoalExecutionCaptureReply{Selected: true, Snapshot: linked}, nil
	}
	var principal, standing, conversation, role, reason string
	err = tx.QueryRow(ctx, `SELECT principal_id,standing_agent_id,conversation_id,work_role,reason FROM goal_operation_selections WHERE operation_id=?`, string(source.CallerOperationID)).Scan(&principal, &standing, &conversation, &role, &reason)
	if err != nil {
		return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: accepted Jobs caller has no durable goal selection: %w", err)
	}
	if request.ExplicitGoalID != "" {
		return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: explicit goal does not override a non-selected Jobs caller")
	}
	if principal != string(request.PrincipalID) || standing != string(source.ParentStandingAgentID) || conversation != string(source.ParentConversationID) || role != "primary" && role != "delegated" {
		return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: Jobs caller selection differs from its accepted parent coordinates")
	}
	if role == "delegated" {
		if reason != "inherited_parent_not_goal_attributed" && reason != "dag_run_without_agent_caller" {
			return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: delegated Jobs caller has an invalid no-goal disposition")
		}
		if err = requireSelectionLineage(ctx, tx, source.CallerOperationID); err != nil {
			return seam.GoalExecutionCaptureReply{}, err
		}
	}
	if err = recordExecutionSelection(ctx, tx, request, "inherited_parent_not_goal_attributed"); err != nil {
		return seam.GoalExecutionCaptureReply{}, err
	}
	if err = recordDAGGoalSource(ctx, tx, request.OperationID, *source); err != nil {
		return seam.GoalExecutionCaptureReply{}, err
	}
	if err = tx.Commit(); err != nil {
		return seam.GoalExecutionCaptureReply{}, err
	}
	return seam.GoalExecutionCaptureReply{Reason: "inherited_parent_not_goal_attributed"}, nil
}

func insertDAGSnapshot(ctx context.Context, tx *ledger.WriteTx, snapshot seam.GoalExecutionSnapshot) error {
	spec, err := json.Marshal(snapshot.Spec)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO goal_operation_snapshots(operation_id,goal_id,goal_revision,principal_id,standing_agent_id,conversation_id,work_role,parent_operation_id,work_origin_id,spec_json,captured_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`, string(snapshot.OperationID), string(snapshot.GoalID), snapshot.GoalRevision, string(snapshot.PrincipalID), string(snapshot.StandingAgentID), string(snapshot.ConversationID), snapshot.WorkRole, string(snapshot.ParentOperationID), string(snapshot.WorkOriginID), string(spec), snapshot.CapturedAt.Format(time.RFC3339Nano))
	return err
}

func recordDAGGoalSource(ctx context.Context, tx *ledger.WriteTx, operation seam.OpaqueID, source seam.DAGGoalSource) error {
	var caller any
	if source.CallerOperationID != "" {
		caller = string(source.CallerOperationID)
	}
	_, err := tx.Exec(ctx, `INSERT INTO goal_operation_dag_sources(operation_id,run_id,task_id,attempt_id,work_origin_id,caller_operation_id,caller_tool_call_id,caller_request_digest,parent_conversation_id,parent_standing_agent_id,captured_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`, string(operation), string(source.RunID), string(source.TaskID), string(source.AttemptID), string(source.WorkOriginID), caller, string(source.CallerToolCallID), source.CallerRequestDigest, string(source.ParentConversationID), string(source.ParentStandingAgentID), time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

// GoalExecutionForDAGWorkOrigin resolves the selected snapshot linked to this
// exact canonical DAG run and child work origin. A producer resource ID is a
// run ID, never a provider operation ID.
func (s *Store) GoalExecutionForDAGWorkOrigin(ctx context.Context, runID, origin seam.OpaqueID) (seam.GoalExecutionCaptureReply, error) {
	if runID == "" || origin == "" {
		return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: exact DAG run and work origin required")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.GoalExecutionCaptureReply{}, err
	}
	defer tx.Close()
	var goalID, parentOperation string
	var revision uint64
	err = tx.QueryRow(ctx, `SELECT goal_id,goal_revision,parent_operation_id FROM goal_child_origins WHERE work_origin_id=?`, string(origin)).Scan(&goalID, &revision, &parentOperation)
	if err == sql.ErrNoRows {
		return seam.GoalExecutionCaptureReply{}, nil
	}
	if err != nil {
		return seam.GoalExecutionCaptureReply{}, err
	}
	var operation seam.OpaqueID
	err = tx.QueryRow(ctx, `SELECT d.operation_id FROM goal_operation_dag_sources d
		JOIN goal_operation_snapshots s ON s.operation_id=d.operation_id
		WHERE d.run_id=? AND d.work_origin_id=? AND d.caller_operation_id=?
		AND s.goal_id=? AND s.goal_revision=? AND s.parent_operation_id=? AND s.work_role='delegated'
		ORDER BY d.captured_at DESC,d.operation_id DESC LIMIT 1`, string(runID), string(origin), parentOperation,
		goalID, revision, parentOperation).Scan(&operation)
	if err == sql.ErrNoRows {
		return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: linked DAG work origin has no exact selected worker snapshot")
	}
	if err != nil {
		return seam.GoalExecutionCaptureReply{}, err
	}
	snapshot, found, err := readExecutionSnapshot(ctx, tx, operation)
	if err != nil {
		return seam.GoalExecutionCaptureReply{}, err
	}
	if !found || snapshot.GoalID != seam.OpaqueID(goalID) || snapshot.GoalRevision != revision || snapshot.ParentOperationID != seam.OpaqueID(parentOperation) || snapshot.WorkOriginID != origin {
		return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: exact DAG worker snapshot differs from its linked origin")
	}
	return seam.GoalExecutionCaptureReply{Selected: true, Snapshot: snapshot}, nil
}

func validateDAGSourceReplay(ctx context.Context, tx *ledger.WriteTx, request seam.GoalExecutionCapture) error {
	if request.DAGSource == nil {
		var found int
		err := tx.QueryRow(ctx, `SELECT 1 FROM goal_operation_dag_sources WHERE operation_id=?`, string(request.OperationID)).Scan(&found)
		if err == sql.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		return fmt.Errorf("goals: Jobs source replay omitted its exact qualified source")
	}
	s := request.DAGSource
	if s.OperationID != request.OperationID || s.PrincipalID != request.PrincipalID {
		return fmt.Errorf("goals: Jobs source replay does not match its provider operation and principal")
	}
	var run, task, attempt, origin, caller, call, digest, parentConversation, parentStanding string
	err := tx.QueryRow(ctx, `SELECT run_id,task_id,attempt_id,work_origin_id,COALESCE(caller_operation_id,''),caller_tool_call_id,caller_request_digest,parent_conversation_id,parent_standing_agent_id FROM goal_operation_dag_sources WHERE operation_id=?`, string(request.OperationID)).Scan(&run, &task, &attempt, &origin, &caller, &call, &digest, &parentConversation, &parentStanding)
	if err != nil {
		return fmt.Errorf("goals: Jobs source replay lineage unavailable: %w", err)
	}
	if run != string(s.RunID) || task != string(s.TaskID) || attempt != string(s.AttemptID) || origin != string(s.WorkOriginID) || caller != string(s.CallerOperationID) || call != string(s.CallerToolCallID) || digest != s.CallerRequestDigest || parentConversation != string(s.ParentConversationID) || parentStanding != string(s.ParentStandingAgentID) {
		return fmt.Errorf("goals: Jobs source replay differs from its exact qualified lineage")
	}
	return nil
}
