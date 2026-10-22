package goals

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// CompletionAccountingReceiptsForAttempt resolves exact memberships and
// completed receipts whose revision includes each membership.
func (s *Store) CompletionAccountingReceiptsForAttempt(ctx context.Context, attempt seam.OpaqueID) ([]seam.GoalCompletionAccountingRef, error) {
	if s == nil || s.ledger == nil || attempt == "" {
		return nil, fmt.Errorf("goals: exact usage attempt is required")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	rows, err := tx.Query(ctx, `SELECT g.principal_id,m.goal_id,m.goal_revision,c.receipt_json
FROM goal_usage_memberships m JOIN goals g ON g.goal_id=m.goal_id
JOIN goal_commands c ON c.goal_id=m.goal_id WHERE m.attempt_id=? ORDER BY c.created_at,c.receipt_id`, string(attempt))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	refs := make([]seam.GoalCompletionAccountingRef, 0)
	seen := make(map[seam.OpaqueID]bool)
	for rows.Next() {
		var principal, goal, raw string
		var membershipRevision uint64
		if err = rows.Scan(&principal, &goal, &membershipRevision, &raw); err != nil {
			return nil, err
		}
		var receipt seam.GoalReceipt
		if err = json.Unmarshal([]byte(raw), &receipt); err != nil {
			return nil, fmt.Errorf("goals: retained completion receipt is invalid: %w", err)
		}
		if receipt.Action != seam.GoalComplete || receipt.State != seam.GoalCompleted || receipt.Revision < membershipRevision || seen[receipt.ReceiptID] {
			continue
		}
		seen[receipt.ReceiptID] = true
		refs = append(refs, seam.GoalCompletionAccountingRef{PrincipalID: seam.OpaqueID(principal), GoalID: seam.OpaqueID(goal), ReceiptID: receipt.ReceiptID,
			CompletionRevision: receipt.Revision, MembershipRevision: membershipRevision})
	}
	return refs, rows.Err()
}

func (s *Store) CompletionAccountingReceiptsForGoal(ctx context.Context, principal, goal seam.OpaqueID) ([]seam.GoalReceipt, error) {
	if s == nil || s.ledger == nil || principal == "" || goal == "" {
		return nil, fmt.Errorf("goals: exact principal and goal are required")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	var owner string
	if err = tx.QueryRow(ctx, `SELECT principal_id FROM goals WHERE goal_id=?`, string(goal)).Scan(&owner); err != nil {
		return nil, err
	}
	if owner != string(principal) {
		return nil, fmt.Errorf("goals: goal is outside caller scope")
	}
	rows, err := tx.Query(ctx, `SELECT receipt_json FROM goal_commands WHERE goal_id=? ORDER BY created_at,receipt_id`, string(goal))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	receipts := make([]seam.GoalReceipt, 0, 1)
	for rows.Next() {
		var raw string
		var receipt seam.GoalReceipt
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(raw), &receipt); err != nil {
			return nil, fmt.Errorf("goals: retained receipt is invalid: %w", err)
		}
		if receipt.Action == seam.GoalComplete && receipt.State == seam.GoalCompleted {
			receipts = append(receipts, receipt)
		}
	}
	return receipts, rows.Err()
}

// CompletedAccountingRecoveryPage walks every completed goal in stable keyset
// order. The caller owns the background lifetime and repeats until cursor empty.
func (s *Store) CompletedAccountingRecoveryPage(ctx context.Context, cursor string, limit int) (seam.GoalAccountingRecoveryPage, error) {
	if s == nil || s.ledger == nil {
		return seam.GoalAccountingRecoveryPage{}, fmt.Errorf("goals: authority unavailable")
	}
	if limit == 0 {
		limit = 25
	}
	if limit < 1 || limit > maxGoalPage {
		return seam.GoalAccountingRecoveryPage{}, fmt.Errorf("goals: recovery page size must be between 1 and %d", maxGoalPage)
	}
	afterTime, afterID, err := decodeCursor(cursor)
	if err != nil {
		return seam.GoalAccountingRecoveryPage{}, err
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.GoalAccountingRecoveryPage{}, err
	}
	defer tx.Close()
	rows, err := tx.Query(ctx, `SELECT goal_id,principal_id,created_at FROM goals
WHERE state=? AND (created_at>? OR (created_at=? AND goal_id>?))
ORDER BY created_at,goal_id LIMIT ?`, string(seam.GoalCompleted), afterTime, afterTime, afterID, limit+1)
	if err != nil {
		return seam.GoalAccountingRecoveryPage{}, err
	}
	defer rows.Close()
	entries := make([]seam.GoalAccountingRecoveryTarget, 0, limit+1)
	createdAt := make([]string, 0, limit+1)
	for rows.Next() {
		var goal, principal, created string
		if err = rows.Scan(&goal, &principal, &created); err != nil {
			return seam.GoalAccountingRecoveryPage{}, err
		}
		entries = append(entries, seam.GoalAccountingRecoveryTarget{GoalID: seam.OpaqueID(goal), PrincipalID: seam.OpaqueID(principal)})
		createdAt = append(createdAt, created)
	}
	if err = rows.Err(); err != nil {
		return seam.GoalAccountingRecoveryPage{}, err
	}
	more := len(entries) > limit
	if more {
		entries = entries[:limit]
	}
	out := seam.GoalAccountingRecoveryPage{Goals: entries}
	if more {
		out.NextCursor = encodeCursor(createdAt[limit-1], string(entries[limit-1].GoalID))
	}
	return out, nil
}
