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

func captureInheritedGoalExecution(ctx context.Context, tx *ledger.WriteTx, request seam.GoalExecutionCapture) (seam.GoalExecutionCaptureReply, error) {
	if request.InheritedParentOperationID == "" || request.InheritedWorkOriginID == "" || request.WorkRole != "delegated" {
		return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: inherited child capture needs exact parent, work origin, and delegated role")
	}
	parent, found, err := readExecutionSnapshot(ctx, tx, request.InheritedParentOperationID)
	if err != nil {
		return seam.GoalExecutionCaptureReply{}, err
	}
	if !found {
		if request.ExplicitGoalID != "" {
			return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: explicit child goal requires an immutable parent goal snapshot")
		}
		var principal, parentRole, reason string
		err = tx.QueryRow(ctx, `SELECT principal_id,work_role,reason FROM goal_operation_selections WHERE operation_id=?`, string(request.InheritedParentOperationID)).Scan(&principal, &parentRole, &reason)
		if err != nil {
			return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: parent goal selection unavailable: %w", err)
		}
		if principal != string(request.PrincipalID) || parentRole != "primary" && parentRole != "delegated" {
			return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: parent goal selection does not match child principal and lineage")
		}
		if parentRole == "delegated" && reason != "inherited_parent_not_goal_attributed" && reason != "dag_run_without_agent_caller" {
			return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: delegated parent has an invalid non-selected goal disposition")
		}
		if parentRole == "delegated" {
			if err = requireSelectionLineage(ctx, tx, request.InheritedParentOperationID); err != nil {
				return seam.GoalExecutionCaptureReply{}, err
			}
		}
		reason = "inherited_parent_not_goal_attributed"
		if err = recordExecutionSelection(ctx, tx, request, reason); err != nil {
			return seam.GoalExecutionCaptureReply{}, err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO goal_operation_selection_origins(operation_id,parent_operation_id,work_origin_id,captured_at) VALUES(?,?,?,?)`, string(request.OperationID), string(request.InheritedParentOperationID), string(request.InheritedWorkOriginID), time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return seam.GoalExecutionCaptureReply{}, err
		}
		if err = tx.Commit(); err != nil {
			return seam.GoalExecutionCaptureReply{}, err
		}
		return seam.GoalExecutionCaptureReply{Reason: reason}, nil
	}
	var goalID, parentID string
	var revision uint64
	if err := tx.QueryRow(ctx, `SELECT goal_id,goal_revision,parent_operation_id FROM goal_child_origins WHERE work_origin_id=?`, string(request.InheritedWorkOriginID)).Scan(&goalID, &revision, &parentID); err != nil {
		return seam.GoalExecutionCaptureReply{}, err
	}
	if parentID != string(request.InheritedParentOperationID) || request.ExplicitGoalID != "" && goalID != string(request.ExplicitGoalID) {
		return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: child work origin does not match exact inherited parent attribution")
	}
	var goalPrincipal, goalOwnerStanding string
	if err = tx.QueryRow(ctx, `SELECT principal_id,standing_agent_id FROM goals WHERE goal_id=?`, goalID).Scan(&goalPrincipal, &goalOwnerStanding); err != nil {
		return seam.GoalExecutionCaptureReply{}, err
	}
	if parent.GoalID != seam.OpaqueID(goalID) || parent.GoalRevision != revision || parent.PrincipalID != request.PrincipalID ||
		goalPrincipal != string(request.PrincipalID) || parent.StandingAgentID != seam.OpaqueID(goalOwnerStanding) {
		return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: inherited child origin does not match the immutable parent snapshot")
	}
	snapshot := parent
	snapshot.OperationID = request.OperationID
	snapshot.ConversationID = request.ConversationID
	snapshot.WorkRole = "delegated"
	snapshot.ParentOperationID = request.InheritedParentOperationID
	snapshot.WorkOriginID = request.InheritedWorkOriginID
	snapshot.CapturedAt = time.Now().UTC()
	specBytes, err := json.Marshal(snapshot.Spec)
	if err != nil {
		return seam.GoalExecutionCaptureReply{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO goal_operation_snapshots(operation_id,goal_id,goal_revision,principal_id,standing_agent_id,conversation_id,work_role,parent_operation_id,work_origin_id,spec_json,captured_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`, string(snapshot.OperationID), string(snapshot.GoalID), snapshot.GoalRevision, string(snapshot.PrincipalID), string(snapshot.StandingAgentID), string(snapshot.ConversationID), snapshot.WorkRole, string(snapshot.ParentOperationID), string(snapshot.WorkOriginID), string(specBytes), snapshot.CapturedAt.Format(time.RFC3339Nano))
	if err != nil {
		return seam.GoalExecutionCaptureReply{}, err
	}
	if err = tx.Commit(); err != nil {
		return seam.GoalExecutionCaptureReply{}, err
	}
	return seam.GoalExecutionCaptureReply{Selected: true, Snapshot: snapshot}, nil
}

func validateSelectionLineageReplay(ctx context.Context, tx *ledger.WriteTx, request seam.GoalExecutionCapture) error {
	if request.DAGSource != nil {
		return validateDAGSourceReplay(ctx, tx, request)
	}
	if request.InheritedParentOperationID == "" && request.InheritedWorkOriginID == "" {
		if request.WorkRole == "delegated" {
			return fmt.Errorf("goals: delegated selection replay is missing its parent lineage")
		}
		var operation string
		err := tx.QueryRow(ctx, `SELECT operation_id FROM goal_operation_selection_origins WHERE operation_id=?`, string(request.OperationID)).Scan(&operation)
		if err == nil {
			return fmt.Errorf("goals: inherited selection replay requires its exact parent lineage")
		}
		if err == sql.ErrNoRows {
			return nil
		}
		return err
	}
	if request.WorkRole != "delegated" || request.InheritedParentOperationID == "" || request.InheritedWorkOriginID == "" {
		return fmt.Errorf("goals: inherited selection replay needs exact parent, origin, and delegated role")
	}
	var parent, origin string
	err := tx.QueryRow(ctx, `SELECT parent_operation_id,work_origin_id FROM goal_operation_selection_origins WHERE operation_id=?`, string(request.OperationID)).Scan(&parent, &origin)
	if err != nil {
		return fmt.Errorf("goals: inherited selection lineage unavailable: %w", err)
	}
	if parent != string(request.InheritedParentOperationID) || origin != string(request.InheritedWorkOriginID) {
		return fmt.Errorf("goals: inherited selection replay differs from its exact parent lineage")
	}
	return nil
}

func requireSelectionLineage(ctx context.Context, tx *ledger.WriteTx, operation seam.OpaqueID) error {
	var parent, origin string
	err := tx.QueryRow(ctx, `SELECT parent_operation_id,work_origin_id FROM goal_operation_selection_origins WHERE operation_id=?`, string(operation)).Scan(&parent, &origin)
	if err == sql.ErrNoRows {
		var run, origin string
		err = tx.QueryRow(ctx, `SELECT run_id,work_origin_id FROM goal_operation_dag_sources WHERE operation_id=?`, string(operation)).Scan(&run, &origin)
		if err == nil && run != "" && origin != "" {
			return nil
		}
	}
	if err != nil {
		return fmt.Errorf("goals: delegated parent selection lineage unavailable: %w", err)
	}
	if parent == "" || origin == "" {
		return fmt.Errorf("goals: delegated parent selection lineage is incomplete")
	}
	return nil
}
