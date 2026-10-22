package goals

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const goalColumns = `goal_id,principal_id,standing_agent_id,original_target_json,spec_json,state,blocker_json,revision,created_at,updated_at`

type goalRowScanner interface{ Scan(...any) error }

func scanGoalRow(scanner goalRowScanner) (goalRow, error) {
	var row goalRow
	err := scanner.Scan(&row.id, &row.principal, &row.standing, &row.original, &row.spec,
		&row.state, &row.blocker, &row.revision, &row.created, &row.updated)
	return row, err
}

// Read only base rows while holding the database snapshot. Target resolution
// uses the conversation owner after Close, never a nested reader-pool lease.
func (s *Store) readGoalCandidates(ctx context.Context, q seam.GoalReadQuery, stamp, id string) ([]goalRow, uint64, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, 0, err
	}
	defer tx.Close()
	var revision uint64
	if err = tx.QueryRow(ctx, "SELECT revision FROM goals_meta WHERE singleton=1").Scan(&revision); err != nil {
		return nil, 0, err
	}
	rows, err := tx.Query(ctx, `SELECT `+goalColumns+` FROM goals
WHERE principal_id=? AND (?='' OR standing_agent_id=?) AND (?='' OR goal_id=?)
AND (?=0 OR state<>'completed') AND (created_at>? OR (created_at=? AND goal_id>?))
ORDER BY created_at,goal_id LIMIT ?`, q.PrincipalID, q.StandingAgentID, q.StandingAgentID,
		q.GoalID, q.GoalID, q.ExcludeCompleted, stamp, stamp, id, maxGoalPage)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var result []goalRow
	for rows.Next() {
		row, err := scanGoalRow(rows)
		if err != nil {
			return nil, 0, err
		}
		result = append(result, row)
	}
	return result, revision, rows.Err()
}

func (s *Store) readProjectedGoalPage(ctx context.Context, q seam.GoalReadQuery) (reply seam.GoalReadReply, resultErr error) {
	return s.readGoalSelection(ctx, q, false)
}

func (s *Store) readGoalSelection(ctx context.Context, q seam.GoalReadQuery, coreOnly bool) (reply seam.GoalReadReply, resultErr error) {
	started, scanned := time.Now(), 0
	defer func() {
		s.log.Debug("goal projected read observed", "module", "goals", "projection", q.Projection,
			"goal_id", q.GoalID, "conversation_id", q.ConversationID, "exclude_completed", q.ExcludeCompleted,
			"candidate_rows", scanned, "returned_goals", len(reply.Goals), "has_next_page", reply.NextCursor != "",
			"history_omitted", q.Projection == seam.GoalReadCurrent, "failed", resultErr != nil,
			"selection_only", coreOnly,
			"duration_ms", time.Since(started).Milliseconds())
	}()
	if q.PrincipalID == "" || (q.GoalID == "" && q.StandingAgentID == "") {
		return seam.GoalReadReply{}, fmt.Errorf("goals: caller principal and exact list scope are required")
	}
	limit := q.Limit
	if limit == 0 {
		limit = 25
	}
	if limit < 1 || limit > maxGoalPage {
		return seam.GoalReadReply{}, fmt.Errorf("goals: page size must be between 1 and %d", maxGoalPage)
	}
	stamp, id, err := decodeCursor(q.Cursor)
	if err != nil {
		return seam.GoalReadReply{}, err
	}
	out := seam.GoalReadReply{Projection: q.Projection, Goals: []seam.GoalView{}}
	var selected []goalRow
	var targets []seam.GoalTarget
	for len(selected) <= limit {
		rows, revision, err := s.readGoalCandidates(ctx, q, stamp, id)
		if err != nil {
			return seam.GoalReadReply{}, err
		}
		out.OwnerRevision = revision
		scanned += len(rows)
		for _, row := range rows {
			view, err := goalViewCore(row)
			if err != nil {
				return seam.GoalReadReply{}, err
			}
			target := s.projectGoalTarget(ctx, view.Target)
			if q.ConversationID != "" && (target.ChainState == "unavailable" || target.Current.ConversationID != q.ConversationID) {
				continue
			}
			selected, targets = append(selected, row), append(targets, target)
			if len(selected) > limit {
				break
			}
		}
		if len(rows) < maxGoalPage || len(selected) > limit {
			break
		}
		last := rows[len(rows)-1]
		stamp, id = last.created, last.id
	}
	if len(selected) > limit {
		selected, targets = selected[:limit], targets[:limit]
		last := selected[len(selected)-1]
		out.NextCursor = encodeCursor(last.created, last.id)
	}
	if len(selected) == 0 {
		return out, nil
	}
	if coreOnly {
		for i, row := range selected {
			view, err := goalViewCore(row)
			if err != nil {
				return seam.GoalReadReply{}, err
			}
			view.Target, view.HistoryOmitted = targets[i], true
			out.Goals = append(out.Goals, view)
		}
		return out, nil
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.GoalReadReply{}, err
	}
	defer tx.Close()
	if err := tx.QueryRow(ctx, "SELECT revision FROM goals_meta WHERE singleton=1").Scan(&out.OwnerRevision); err != nil {
		return seam.GoalReadReply{}, err
	}
	for i, candidate := range selected {
		// Refresh the core and its selected detail in one snapshot. Original
		// goal targets are immutable; their separately observed chain is retained.
		row, err := scanGoalRow(tx.QueryRow(ctx, `SELECT `+goalColumns+` FROM goals WHERE goal_id=? AND principal_id=?`, candidate.id, q.PrincipalID))
		if err != nil {
			return seam.GoalReadReply{}, err
		}
		if q.ExcludeCompleted && row.state == string(seam.GoalCompleted) {
			continue
		}
		var view seam.GoalView
		if q.Projection == seam.GoalReadCurrent {
			view, err = s.loadCurrentGoalView(ctx, tx, row)
		} else {
			view, err = s.loadGoalView(ctx, tx, row)
		}
		if err != nil {
			return seam.GoalReadReply{}, err
		}
		view.Target = targets[i]
		out.Goals = append(out.Goals, view)
	}
	return out, nil
}
