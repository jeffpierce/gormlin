package goals

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) GoalChildAttributionRecoveryPage(ctx context.Context, cursor string, limit int) (seam.GoalChildAttributionPage, error) {
	var out seam.GoalChildAttributionPage
	if limit < 0 || limit > 100 {
		return out, fmt.Errorf("goals: attribution recovery page bounds are invalid")
	}
	if limit == 0 {
		limit = 25
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	rows, err := tx.Query(ctx, `SELECT c.goal_id,c.goal_revision,g.principal_id,g.standing_agent_id,c.work_origin_id,c.parent_operation_id,
		p.operation_id,p.goal_id,p.goal_revision,p.principal_id,p.standing_agent_id,p.work_role,p.work_origin_id,p.spec_json,r.spec_json
		FROM goal_child_origins c JOIN goals g ON g.goal_id=c.goal_id
		LEFT JOIN goal_operation_snapshots p ON p.operation_id=c.parent_operation_id
		LEFT JOIN goal_revisions r ON r.goal_id=c.goal_id AND r.revision=c.goal_revision
		WHERE c.work_origin_id>? ORDER BY c.work_origin_id LIMIT ?`, cursor, limit+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var c seam.GoalChildAttributionCandidate
		var parentOp, parentGoal, parentPrincipal, parentStanding, parentRole, parentOrigin, parentSpec, revisionSpec sql.NullString
		var parentRevision sql.NullInt64
		if err = rows.Scan(&c.GoalID, &c.GoalRevision, &c.PrincipalID, &c.StandingAgentID, &c.WorkOriginID, &c.ParentOperationID,
			&parentOp, &parentGoal, &parentRevision, &parentPrincipal, &parentStanding, &parentRole, &parentOrigin, &parentSpec, &revisionSpec); err != nil {
			return out, err
		}
		c.ParentSnapshotFound = parentOp.Valid
		if parentOrigin.Valid {
			c.ParentWorkOriginID = seam.OpaqueID(parentOrigin.String)
		}
		if parentRole.Valid {
			c.ParentWorkRole = parentRole.String
		}
		parentSpecMatches := parentSpec.Valid && revisionSpec.Valid && equalGoalSpecJSON(parentSpec.String, revisionSpec.String)
		c.ParentSnapshotValid = parentOp.Valid && parentOp.String == string(c.ParentOperationID) &&
			parentGoal.Valid && parentGoal.String == string(c.GoalID) && parentRevision.Valid && parentRevision.Int64 > 0 && uint64(parentRevision.Int64) == c.GoalRevision &&
			parentPrincipal.Valid && parentPrincipal.String == string(c.PrincipalID) &&
			parentStanding.Valid && parentStanding.String == string(c.StandingAgentID) &&
			parentRole.Valid && (parentRole.String == "primary" || parentRole.String == "delegated") &&
			(parentRole.String != "delegated" || parentOrigin.Valid && parentOrigin.String != "") && parentSpecMatches
		out.Candidates = append(out.Candidates, c)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	if len(out.Candidates) > limit {
		out.Candidates = out.Candidates[:limit]
		out.NextCursor = string(out.Candidates[len(out.Candidates)-1].WorkOriginID)
	}
	if out.Candidates == nil {
		out.Candidates = []seam.GoalChildAttributionCandidate{}
	}
	return out, nil
}

func equalGoalSpecJSON(left, right string) bool {
	var a, b seam.GoalSpec
	if json.Unmarshal([]byte(left), &a) != nil || json.Unmarshal([]byte(right), &b) != nil {
		return false
	}
	canonicalA, errA := json.Marshal(a)
	canonicalB, errB := json.Marshal(b)
	return errA == nil && errB == nil && string(canonicalA) == string(canonicalB)
}

var _ seam.GoalChildAttributionRecovery = (*Store)(nil)
