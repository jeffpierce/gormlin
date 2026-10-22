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

const goalHistoryPage = 100

func (s *Store) loadProgress(ctx context.Context, tx *ledger.ReadTx, view *seam.GoalView) error {
	rows, err := tx.Query(ctx, `SELECT progress_json FROM goal_progress WHERE goal_id=? ORDER BY sequence DESC LIMIT ?`, string(view.GoalID), goalHistoryPage+1)
	if err != nil {
		return err
	}
	defer rows.Close()
	var reverse []seam.GoalProgress
	for rows.Next() {
		var raw string
		var item seam.GoalProgress
		if err = rows.Scan(&raw); err != nil {
			return err
		}
		if err = json.Unmarshal([]byte(raw), &item); err != nil {
			return err
		}
		reverse = append(reverse, item)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if len(reverse) > goalHistoryPage {
		reverse = reverse[:goalHistoryPage]
		view.HistoryHasMore = true
	}
	for i := len(reverse) - 1; i >= 0; i-- {
		view.Progress = append(view.Progress, reverse[i])
	}
	return nil
}

func normalizeContinuationProjection(ctx context.Context, tx *ledger.ReadTx, item *seam.GoalContinuationDecision) error {
	if item.BudgetObservations != nil {
		if item.Target.SuccessorLinks == nil {
			item.Target.SuccessorLinks = []seam.GoalTargetSuccessor{}
		}
		return nil
	}
	var specJSON string
	if err := tx.QueryRow(ctx, `SELECT spec_json FROM goal_revisions WHERE goal_id=? AND revision=?`, string(item.GoalID), item.GoalRevision).Scan(&specJSON); err != nil {
		return fmt.Errorf("goals: continuation revision budget selection unavailable: %w", err)
	}
	return normalizeContinuationProjectionSpec(item, specJSON)
}

func normalizeContinuationProjectionSpec(item *seam.GoalContinuationDecision, specJSON string) error {
	if item.Target.SuccessorLinks == nil {
		item.Target.SuccessorLinks = []seam.GoalTargetSuccessor{}
	}
	var spec seam.GoalSpec
	if err := json.Unmarshal([]byte(specJSON), &spec); err != nil {
		return fmt.Errorf("goals: continuation revision specification invalid: %w", err)
	}
	projectMissingContinuationBudgets(item, spec.Budgets)
	return nil
}

func (s *Store) loadReceipts(ctx context.Context, tx *ledger.ReadTx, view *seam.GoalView) error {
	rows, err := tx.Query(ctx, `SELECT receipt_json FROM goal_commands WHERE goal_id=? ORDER BY created_at DESC,command_id DESC LIMIT ?`, string(view.GoalID), goalHistoryPage+1)
	if err != nil {
		return err
	}
	defer rows.Close()
	var reverse []seam.GoalReceipt
	for rows.Next() {
		var raw string
		var receipt seam.GoalReceipt
		if err = rows.Scan(&raw); err != nil {
			return err
		}
		if err = json.Unmarshal([]byte(raw), &receipt); err != nil {
			return err
		}
		reverse = append(reverse, receipt)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if len(reverse) > goalHistoryPage {
		reverse = reverse[:goalHistoryPage]
		view.HistoryHasMore = true
	}
	for i := len(reverse) - 1; i >= 0; i-- {
		view.Receipts = append(view.Receipts, reverse[i])
		for _, ref := range reverse[i].OperationRefs {
			view.OperationRefs = appendUniqueOperation(view.OperationRefs, ref)
		}
	}
	return nil
}

func (s *Store) loadContinuationDecisions(ctx context.Context, tx *ledger.ReadTx, view *seam.GoalView) error {
	rows, err := tx.Query(ctx, `SELECT decision_json FROM goal_continuation_decisions WHERE goal_id=? ORDER BY created_at DESC,decision_id DESC LIMIT ?`, string(view.GoalID), goalHistoryPage+1)
	if err != nil {
		return err
	}
	defer rows.Close()
	var reverse []seam.GoalContinuationDecision
	for rows.Next() {
		var raw string
		var item seam.GoalContinuationDecision
		if err = rows.Scan(&raw); err != nil {
			return err
		}
		if err = json.Unmarshal([]byte(raw), &item); err != nil {
			return err
		}
		if err = normalizeContinuationProjection(ctx, tx, &item); err != nil {
			return err
		}
		var more bool
		item.RecoveryObservations, more, err = loadContinuationRecoveryObservations(ctx, tx, item.DecisionID)
		if err != nil {
			return err
		}
		if more {
			view.HistoryHasMore = true
		}
		reverse = append(reverse, item)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if len(reverse) > goalHistoryPage {
		reverse = reverse[:goalHistoryPage]
		view.HistoryHasMore = true
	}
	for i := len(reverse) - 1; i >= 0; i-- {
		view.Continuations = append(view.Continuations, reverse[i])
	}
	return nil
}

func (s *Store) loadMemberships(ctx context.Context, tx *ledger.ReadTx, view *seam.GoalView) error {
	rows, err := tx.Query(ctx, `SELECT attempt_id,goal_revision,work_role FROM goal_usage_memberships WHERE goal_id=? ORDER BY attempt_id`, string(view.GoalID))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var item seam.GoalUsageMembership
		var id string
		if err = rows.Scan(&id, &item.GoalRevision, &item.WorkRole); err != nil {
			return err
		}
		item.AttemptID = seam.OpaqueID(id)
		view.UsageAttemptIDs = append(view.UsageAttemptIDs, item.AttemptID)
		view.UsageMemberships = append(view.UsageMemberships, item)
	}
	return rows.Err()
}

func (s *Store) loadUnallocatedMemberships(ctx context.Context, tx *ledger.ReadTx, view *seam.GoalView) error {
	rows, err := tx.Query(ctx, `SELECT attempt_id FROM goal_usage_unallocated WHERE goal_id=? ORDER BY observed_at,attempt_id`, string(view.GoalID))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return err
		}
		view.UnallocatedUsageAttemptIDs = append(view.UnallocatedUsageAttemptIDs, seam.OpaqueID(id))
	}
	return rows.Err()
}

func (s *Store) loadChildren(ctx context.Context, tx *ledger.ReadTx, view *seam.GoalView) error {
	rows, err := tx.Query(ctx, `SELECT work_origin_id,parent_operation_id,state FROM goal_child_origins WHERE goal_id=? ORDER BY work_origin_id`, string(view.GoalID))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, state string
		var parent sql.NullString
		if err = rows.Scan(&id, &parent, &state); err != nil {
			return err
		}
		ref := seam.GoalChildOriginReference{WorkOriginID: seam.OpaqueID(id), State: state}
		if parent.Valid {
			ref.ParentOperationID = seam.OpaqueID(parent.String)
		}
		view.ChildOriginRefs = append(view.ChildOriginRefs, ref)
		if state == "outstanding" {
			view.ChildWorkOrigins = append(view.ChildWorkOrigins, seam.OpaqueID(id))
		}
	}
	return rows.Err()
}

func (s *Store) loadBudgetObservations(ctx context.Context, tx *ledger.ReadTx, view *seam.GoalView) error {
	rows, err := tx.Query(ctx, `SELECT observation_json FROM goal_budget_observations WHERE goal_id=? ORDER BY observed_at DESC,budget_id`, string(view.GoalID))
	if err != nil {
		return err
	}
	defer rows.Close()
	seen := map[seam.OpaqueID]bool{}
	for rows.Next() {
		var raw string
		var observation seam.GoalBudgetObservation
		if err = rows.Scan(&raw); err != nil {
			return err
		}
		if err = json.Unmarshal([]byte(raw), &observation); err != nil {
			return err
		}
		if seen[observation.BudgetID] {
			continue
		}
		seen[observation.BudgetID] = true
		view.BudgetObservations = append(view.BudgetObservations, observation)
	}
	return rows.Err()
}

func (s *Store) loadCancellations(ctx context.Context, tx *ledger.ReadTx, view *seam.GoalView) error {
	rows, err := tx.Query(ctx, `SELECT operation_id,state,cause,observed_at FROM goal_cancellation_observations WHERE goal_id=? ORDER BY observed_at,operation_id`, string(view.GoalID))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var item seam.GoalCancellationObservation
		var operation, stamp string
		if err = rows.Scan(&operation, &item.State, &item.Cause, &stamp); err != nil {
			return err
		}
		item.GoalID = view.GoalID
		item.OperationID = seam.OpaqueID(operation)
		item.ObservedAt, _ = time.Parse(time.RFC3339Nano, stamp)
		view.Cancellations = append(view.Cancellations, item)
	}
	return rows.Err()
}

func appendUniqueOperation(items []seam.GoalOperationReference, value seam.GoalOperationReference) []seam.GoalOperationReference {
	for _, item := range items {
		if item.OperationID == value.OperationID {
			return items
		}
	}
	return append(items, value)
}
