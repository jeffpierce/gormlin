package goals

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func validJoinedOperationAdmission(ctx context.Context, tx *ledger.WriteTx, d seam.GoalContinuationDecision, a seam.GoalContinuationAdmission) (bool, error) {
	if d.BoundaryCommandID != "" {
		var raw string
		err := tx.QueryRow(ctx, `SELECT receipt_json FROM goal_commands WHERE command_id=? AND goal_id=?`, string(d.BoundaryCommandID), string(d.GoalID)).Scan(&raw)
		if err != nil {
			return false, err
		}
		var receipt seam.GoalReceipt
		if err = json.Unmarshal([]byte(raw), &receipt); err != nil {
			return false, err
		}
		_, eligible := controlCommandKind(receipt)
		return receipt.CommandID == d.BoundaryCommandID && receipt.GoalID == a.GoalID && receipt.Revision == a.GoalRevision && eligible, nil
	}
	return validMultiGoalJoinAdmission(ctx, tx, d, a)
}

func validMultiGoalJoinAdmission(ctx context.Context, tx *ledger.WriteTx, d seam.GoalContinuationDecision, a seam.GoalContinuationAdmission) (bool, error) {
	var principal, standing, conversation, role, reason, rawIDs string
	err := tx.QueryRow(ctx, `SELECT principal_id,standing_agent_id,conversation_id,work_role,reason,explicit_goal_ids_json
		FROM goal_operation_selections WHERE operation_id=?`, string(a.OperationID)).Scan(&principal, &standing, &conversation, &role, &reason, &rawIDs)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if reason != "multiple_active_goals" || role != "primary" || a.GoalRevision != d.GoalRevision ||
		conversation != string(d.Target.Current.ConversationID) || standing != string(d.Target.StandingAgentID) {
		return false, nil
	}
	var principalForGoal, standingForGoal string
	if err = tx.QueryRow(ctx, `SELECT principal_id,standing_agent_id FROM goals WHERE goal_id=?`, string(a.GoalID)).Scan(&principalForGoal, &standingForGoal); err != nil {
		return false, err
	}
	if principal != principalForGoal || standing != standingForGoal {
		return false, nil
	}
	var selected []seam.OpaqueID
	if err = json.Unmarshal([]byte(rawIDs), &selected); err != nil {
		return false, fmt.Errorf("goals: multi-goal operation selection is invalid: %w", err)
	}
	for _, id := range selected {
		if id == a.GoalID {
			return true, nil
		}
	}
	return false, nil
}
