package goals

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxGoalPage = 100

type goalRow struct {
	id, principal, standing, original, spec, state, blocker, created, updated string
	revision                                                                  uint64
}

func (s *Store) readGoalPage(ctx context.Context, q seam.GoalReadQuery) (seam.GoalReadReply, error) {
	if q.History != nil {
		return s.readGoalHistory(ctx, q)
	}
	if q.Projection == "" {
		q.Projection = seam.GoalReadDetail
	}
	if q.Projection != seam.GoalReadDetail && q.Projection != seam.GoalReadCurrent {
		return seam.GoalReadReply{}, fmt.Errorf("goals: unknown read projection")
	}
	if q.Projection == seam.GoalReadCurrent || q.ConversationID != "" || q.ExcludeCompleted {
		return s.readProjectedGoalPage(ctx, q)
	}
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
	afterTime, afterID, err := decodeCursor(q.Cursor)
	if err != nil {
		return seam.GoalReadReply{}, err
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.GoalReadReply{}, err
	}
	defer tx.Close()
	var ownerRevision uint64
	if err = tx.QueryRow(ctx, "SELECT revision FROM goals_meta WHERE singleton=1").Scan(&ownerRevision); err != nil {
		return seam.GoalReadReply{}, err
	}
	rows, err := tx.Query(ctx, `SELECT goal_id,principal_id,standing_agent_id,original_target_json,spec_json,state,blocker_json,revision,created_at,updated_at FROM goals
WHERE principal_id=? AND (?='' OR standing_agent_id=?) AND (?='' OR goal_id=?) AND (created_at>? OR (created_at=? AND goal_id>?))
ORDER BY created_at,goal_id LIMIT ?`, string(q.PrincipalID), string(q.StandingAgentID), string(q.StandingAgentID), string(q.GoalID), string(q.GoalID), afterTime, afterTime, afterID, limit+1)
	if err != nil {
		return seam.GoalReadReply{}, err
	}
	defer rows.Close()
	entries := make([]goalRow, 0, limit+1)
	for rows.Next() {
		var row goalRow
		if err = rows.Scan(&row.id, &row.principal, &row.standing, &row.original, &row.spec, &row.state, &row.blocker, &row.revision, &row.created, &row.updated); err != nil {
			return seam.GoalReadReply{}, err
		}
		entries = append(entries, row)
	}
	if err = rows.Err(); err != nil {
		return seam.GoalReadReply{}, err
	}
	more := len(entries) > limit
	if more {
		entries = entries[:limit]
	}
	out := seam.GoalReadReply{Projection: seam.GoalReadDetail, OwnerRevision: ownerRevision, Goals: make([]seam.GoalView, 0, len(entries))}
	for _, row := range entries {
		view, loadErr := s.loadGoalView(ctx, tx, row)
		if loadErr != nil {
			return seam.GoalReadReply{}, loadErr
		}
		out.Goals = append(out.Goals, view)
	}
	if more && len(entries) > 0 {
		last := entries[len(entries)-1]
		out.NextCursor = encodeCursor(last.created, last.id)
	}
	// The conversation resolver owns its own reads. Release this snapshot
	// first so concurrent goal panels cannot exhaust the reader pool while
	// each waits for a nested conversation read.
	if err = tx.Close(); err != nil {
		return seam.GoalReadReply{}, err
	}
	for i := range out.Goals {
		out.Goals[i].Target = s.projectGoalTarget(ctx, out.Goals[i].Target)
	}
	return out, nil
}

func (s *Store) loadGoalView(ctx context.Context, tx *ledger.ReadTx, row goalRow) (seam.GoalView, error) {
	view, err := goalViewCore(row)
	if err != nil {
		return seam.GoalView{}, err
	}
	view.ChildWorkOrigins, view.ChildOriginRefs = []seam.OpaqueID{}, []seam.GoalChildOriginReference{}
	view.UsageAttemptIDs, view.UnallocatedUsageAttemptIDs = []seam.OpaqueID{}, []seam.OpaqueID{}
	view.OperationRefs, view.Receipts = []seam.GoalOperationReference{}, []seam.GoalReceipt{}
	view.Continuations, view.Cancellations = []seam.GoalContinuationDecision{}, []seam.GoalCancellationObservation{}
	view.UsageMemberships = []seam.GoalUsageMembership{}
	view.CompletionAccounting = []seam.GoalAccountingSnapshot{}
	if err := s.loadProgress(ctx, tx, &view); err != nil {
		return seam.GoalView{}, err
	}
	if err := s.loadReceipts(ctx, tx, &view); err != nil {
		return seam.GoalView{}, err
	}
	if err := s.loadContinuationDecisions(ctx, tx, &view); err != nil {
		return seam.GoalView{}, err
	}
	if err := s.loadMemberships(ctx, tx, &view); err != nil {
		return seam.GoalView{}, err
	}
	if err := s.loadUnallocatedMemberships(ctx, tx, &view); err != nil {
		return seam.GoalView{}, err
	}
	if err := s.loadChildren(ctx, tx, &view); err != nil {
		return seam.GoalView{}, err
	}
	if err := s.loadBudgetObservations(ctx, tx, &view); err != nil {
		return seam.GoalView{}, err
	}
	if err := s.loadCancellations(ctx, tx, &view); err != nil {
		return seam.GoalView{}, err
	}
	if err := s.loadCompletionAccounting(ctx, tx, &view); err != nil {
		return seam.GoalView{}, err
	}
	return view, nil
}

func (s *Store) projectGoalTarget(ctx context.Context, target seam.GoalTarget) seam.GoalTarget {
	if s.resolver == nil {
		target.ChainState, target.ChainReason = "unavailable", "conversation successor reader is not composed"
		return target
	}
	resolved, err := s.resolver.ResolveGoalTarget(ctx, target.PrincipalID, target.StandingAgentID, target.Original)
	if err != nil {
		target.ChainState, target.ChainReason = "unavailable", "conversation successor chain could not be observed"
	} else if resolved.PrincipalID != target.PrincipalID || resolved.StandingAgentID != target.StandingAgentID || resolved.Original != target.Original {
		target.ChainState, target.ChainReason = "unavailable", "conversation successor reader returned a different original target"
	} else {
		target = resolved
	}
	return target
}

func encodeCursor(stamp, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(stamp + "\n" + id))
}

func decodeCursor(cursor string) (string, string, error) {
	if cursor == "" {
		return "", "", nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	parts := strings.Split(string(raw), "\n")
	if err != nil || len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", fmt.Errorf("goals: read cursor is invalid")
	}
	return parts[0], parts[1], nil
}
