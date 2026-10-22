package goals

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) RecordGoalUsageAttributionRepair(ctx context.Context, repair seam.GoalUsageAttributionRepair) (bool, error) {
	c := repair.Candidate
	if c.GoalID == "" || c.WorkOriginID == "" || repair.Disposition == "" || repair.Disposition == "attributed" && c.ParentOperationID == "" {
		return false, fmt.Errorf("goals: exact child attribution repair identity required")
	}
	if repair.ObservedAt.IsZero() {
		repair.ObservedAt = time.Now().UTC()
	}
	if repair.Disposition == "attributed" && (repair.AttemptID == "" || !c.ParentSnapshotValid || repair.Source.OriginKind != "child" || repair.Source.OperationID == "") {
		return false, fmt.Errorf("goals: attribution repair lacks complete canonical evidence")
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	productive := false
	var linkedGoal, parentOperation string
	var linkedRevision uint64
	if err = tx.QueryRow(ctx, `SELECT goal_id,goal_revision,parent_operation_id FROM goal_child_origins WHERE work_origin_id=?`, string(c.WorkOriginID)).Scan(&linkedGoal, &linkedRevision, &parentOperation); err != nil {
		return false, err
	}
	if linkedGoal != string(c.GoalID) || linkedRevision != c.GoalRevision || parentOperation != string(c.ParentOperationID) {
		return false, fmt.Errorf("goals: child attribution candidate changed from its durable link")
	}
	var principal, standing string
	if err = tx.QueryRow(ctx, `SELECT principal_id,standing_agent_id FROM goals WHERE goal_id=?`, string(c.GoalID)).Scan(&principal, &standing); err != nil {
		return false, err
	}
	if principal != string(c.PrincipalID) || standing != string(c.StandingAgentID) {
		return false, fmt.Errorf("goals: child attribution candidate scope changed")
	}
	if repair.Disposition == "attributed" {
		conflict, inserted, repairErr := s.repairGoalUsageMembershipTx(ctx, tx, repair)
		if repairErr != nil {
			return false, repairErr
		}
		productive = inserted
		if conflict {
			repair.Disposition = "conflict"
			repair.Cause = "existing immutable goal snapshot or attempt membership names a different attribution"
		}
	}
	if repair.Disposition == "conflict" && repair.AttemptID != "" {
		if _, err = tx.Exec(ctx, `INSERT OR IGNORE INTO goal_usage_unallocated(goal_id,attempt_id,reason,observed_at) VALUES(?,?,?,?)`, string(c.GoalID), string(repair.AttemptID), repair.Cause, repair.ObservedAt.UTC().Format(time.RFC3339Nano)); err != nil {
			return false, err
		}
	}
	newObservation, err := insertAttributionRepairObservation(ctx, tx, repair)
	if err != nil {
		return false, err
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	if newObservation {
		s.logEvent("goal child usage attribution recovery observed", "goal_id", c.GoalID, "goal_revision", c.GoalRevision,
			"work_origin_id", c.WorkOriginID, "parent_operation_id", c.ParentOperationID, "operation_id", repair.Source.OperationID,
			"attempt_id", repair.AttemptID, "disposition", repair.Disposition, "cause_type", repair.Cause)
	}
	return productive, nil
}

func (s *Store) repairGoalUsageMembershipTx(ctx context.Context, tx *ledger.WriteTx, repair seam.GoalUsageAttributionRepair) (bool, bool, error) {
	c, source := repair.Candidate, repair.Source
	if source.WorkOriginID != c.WorkOriginID || source.ParentOperationID != c.ParentOperationID || source.PrincipalID != c.PrincipalID ||
		source.ProducerStandingAgentID == "" || source.ConversationID == "" || source.Target.ConversationID != source.ConversationID || source.Target.StandingAgentID == "" ||
		c.ParentWorkOriginID != "" && source.ParentWorkOriginID != c.ParentWorkOriginID || source.OriginKind != "child" {
		return false, false, fmt.Errorf("goals: canonical child source differs from goal link and parent snapshot")
	}
	var parent seam.GoalExecutionSnapshot
	var found bool
	var err error
	parent, found, err = readExecutionSnapshot(ctx, tx, c.ParentOperationID)
	if err != nil {
		return false, false, err
	}
	if !found || parent.GoalID != c.GoalID || parent.GoalRevision != c.GoalRevision || parent.PrincipalID != c.PrincipalID || parent.StandingAgentID != c.StandingAgentID || !c.ParentSnapshotValid {
		return false, false, fmt.Errorf("goals: exact parent snapshot does not authorize child attribution")
	}
	var revisionSpecJSON string
	if err = tx.QueryRow(ctx, `SELECT spec_json FROM goal_revisions WHERE goal_id=? AND revision=?`, string(c.GoalID), c.GoalRevision).Scan(&revisionSpecJSON); err != nil {
		return false, false, err
	}
	if !equalGoalSpecJSON(mustJSON(parent.Spec), revisionSpecJSON) {
		return false, false, fmt.Errorf("goals: parent snapshot does not match the exact retained goal revision")
	}
	if repair.AttemptID == "" {
		return false, false, fmt.Errorf("goals: exact canonical attempt required")
	}
	child, childFound, err := readExecutionSnapshot(ctx, tx, source.OperationID)
	if err != nil {
		return false, false, err
	}
	if childFound && (child.GoalID != c.GoalID || child.GoalRevision != c.GoalRevision || child.PrincipalID != c.PrincipalID || child.StandingAgentID != c.StandingAgentID || child.WorkRole != "delegated" || child.ParentOperationID != c.ParentOperationID || child.WorkOriginID != c.WorkOriginID) {
		return true, false, nil
	}
	if reason, selected, selectionErr := readExecutionSelection(ctx, tx, source.OperationID); selectionErr != nil {
		return false, false, selectionErr
	} else if selected && reason != "no_active_goal" {
		return true, false, nil
	}
	var gotGoal, gotRole string
	var gotRevision uint64
	memberErr := tx.QueryRow(ctx, `SELECT goal_id,goal_revision,work_role FROM goal_usage_memberships WHERE attempt_id=?`, string(repair.AttemptID)).Scan(&gotGoal, &gotRevision, &gotRole)
	if memberErr == nil && (gotGoal != string(c.GoalID) || gotRevision != c.GoalRevision || gotRole != "delegated") {
		return true, false, nil
	}
	if memberErr != nil && memberErr != sql.ErrNoRows {
		return false, false, memberErr
	}
	productive := false
	if !childFound {
		if _, err = tx.Exec(ctx, `INSERT INTO goal_operation_snapshots(operation_id,goal_id,goal_revision,principal_id,standing_agent_id,conversation_id,work_role,parent_operation_id,work_origin_id,spec_json,captured_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?)`, string(source.OperationID), string(c.GoalID), c.GoalRevision, string(c.PrincipalID), string(c.StandingAgentID), string(source.ConversationID), "delegated", string(c.ParentOperationID), string(c.WorkOriginID), mustJSON(parent.Spec), repair.ObservedAt.UTC().Format(time.RFC3339Nano)); err != nil {
			return false, false, err
		}
		productive = true
	}
	result, err := tx.Exec(ctx, `INSERT OR IGNORE INTO goal_usage_memberships(attempt_id,goal_id,goal_revision,work_role,linked_at) VALUES(?,?,?,?,?)`, string(repair.AttemptID), string(c.GoalID), c.GoalRevision, "delegated", repair.ObservedAt.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return false, false, err
	}
	inserted, err := result.RowsAffected()
	return false, productive || inserted > 0, err
}

func insertAttributionRepairObservation(ctx context.Context, tx *ledger.WriteTx, repair seam.GoalUsageAttributionRepair) (bool, error) {
	repair.ObservedAt = time.Time{}
	raw, err := json.Marshal(repair)
	if err != nil {
		return false, err
	}
	sum := sha256.Sum256(raw)
	key := hex.EncodeToString(sum[:])
	repair.ObservedAt = time.Now().UTC()
	stored, err := json.Marshal(repair)
	if err != nil {
		return false, err
	}
	result, err := tx.Exec(ctx, `INSERT OR IGNORE INTO goal_usage_attribution_repairs(observation_key,goal_id,work_origin_id,attempt_id,disposition,observed_at,observation_json) VALUES(?,?,?,?,?,?,?)`,
		key, string(repair.Candidate.GoalID), string(repair.Candidate.WorkOriginID), string(repair.AttemptID), repair.Disposition, repair.ObservedAt.Format(time.RFC3339Nano), string(stored))
	if err != nil {
		return false, err
	}
	inserted, err := result.RowsAffected()
	return inserted > 0, err
}

func mustJSON(value any) string {
	data, _ := json.Marshal(value)
	return string(data)
}
