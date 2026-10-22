package goalefficiency

import (
	"context"
	"encoding/base64"
	"fmt"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Service) ReadHistory(ctx context.Context, q seam.GoalEfficiencyHistoryQuery) (seam.GoalEfficiencyHistoryReply, error) {
	if err := s.ready(); err != nil {
		return seam.GoalEfficiencyHistoryReply{}, err
	}
	if q.SchemaVersion != seam.SchemaGoalEfficiencyHistory || q.PrincipalID == "" || (q.GoalID == "" && q.StandingAgentID == "") || (q.GoalID != "" && q.StandingAgentID != "") {
		return seam.GoalEfficiencyHistoryReply{}, fmt.Errorf("exact principal and either goal or standing-agent scope required")
	}
	limit := q.Limit
	if limit == 0 {
		limit = 25
	}
	if limit < 1 || limit > 100 {
		return seam.GoalEfficiencyHistoryReply{}, fmt.Errorf("history page size must be between 1 and 100")
	}
	offset, err := decodeCursor(q.Cursor)
	if err != nil {
		return seam.GoalEfficiencyHistoryReply{}, err
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.GoalEfficiencyHistoryReply{}, err
	}
	defer tx.Close()
	var out seam.GoalEfficiencyHistoryReply
	out.Rubrics = make([]seam.GoalEfficiencyRubricVersion, 0)
	out.Acceptances = make([]seam.GoalEfficiencyAcceptanceEvent, 0)
	out.Assessments = make([]seam.GoalEfficiencyAssessment, 0)
	if err = tx.QueryRow(ctx, "SELECT revision FROM goal_efficiency_meta WHERE singleton=1").Scan(&out.OwnerRevision); err != nil {
		return out, err
	}
	where := `principal_id=? AND (?='' OR goal_id=?) AND (?='' OR goal_id IN (SELECT goal_id FROM goals WHERE principal_id=? AND standing_agent_id=?))`
	args := []any{string(q.PrincipalID), string(q.GoalID), string(q.GoalID), string(q.StandingAgentID), string(q.PrincipalID), string(q.StandingAgentID)}
	more := false
	if more, err = readPage(ctx, tx, "goal_efficiency_rubrics", "principal_id=?", []any{string(q.PrincipalID)}, limit, offset, &out.Rubrics); err != nil {
		return out, err
	}
	pageMore, err := readPage(ctx, tx, "goal_efficiency_acceptances", where, args, limit, offset, &out.Acceptances)
	if err != nil {
		return out, err
	}
	more = more || pageMore
	pageMore, err = readPage(ctx, tx, "goal_efficiency_assessments", where, args, limit, offset, &out.Assessments)
	if err != nil {
		return out, err
	}
	more = more || pageMore
	if more {
		out.NextCursor = encodeCursor(offset + limit)
	}
	return out, nil
}

func readPage[T any](ctx context.Context, tx *ledger.ReadTx, table, where string, args []any, limit, offset int, out *[]T) (bool, error) {
	query := "SELECT record_json FROM " + table + " WHERE " + where + " ORDER BY created_at DESC,rowid DESC LIMIT ? OFFSET ?"
	params := append(append([]any{}, args...), limit+1, offset)
	rows, err := tx.Query(ctx, query, params...)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	items := make([]T, 0, limit+1)
	for rows.Next() {
		var raw string
		if err = rows.Scan(&raw); err != nil {
			return false, err
		}
		var item T
		if err = unmarshal(raw, &item); err != nil {
			return false, err
		}
		items = append(items, item)
	}
	if err = rows.Err(); err != nil {
		return false, err
	}
	more := len(items) > limit
	if more {
		items = items[:limit]
	}
	*out = items
	return more, nil
}

func decodeCursor(cursor string) (int, error) {
	if cursor == "" {
		return 0, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return 0, fmt.Errorf("invalid history cursor")
	}
	n, err := strconv.Atoi(string(b))
	if err != nil || n < 0 {
		return 0, fmt.Errorf("invalid history cursor")
	}
	return n, nil
}

func encodeCursor(n int) string { return base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(n))) }
