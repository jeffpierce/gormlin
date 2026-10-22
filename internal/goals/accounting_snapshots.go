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

// AppendGoalAccountingSnapshot retains a completion-time view. The exact
// receipt and evidence fingerprint make retry after uncertain commit harmless.
func (s *Store) AppendGoalAccountingSnapshot(ctx context.Context, snapshot seam.GoalAccountingSnapshot) (seam.GoalAccountingSnapshot, error) {
	if s == nil || s.ledger == nil || snapshot.GoalID == "" || snapshot.CompletionReceiptID == "" || snapshot.EvidenceFingerprint == "" {
		return seam.GoalAccountingSnapshot{}, fmt.Errorf("goals: exact completion receipt and evidence fingerprint required")
	}
	if snapshot.State != "provisional" && snapshot.State != "settled" {
		return seam.GoalAccountingSnapshot{}, fmt.Errorf("goals: accounting snapshot state must be provisional or settled")
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return seam.GoalAccountingSnapshot{}, err
	}
	defer tx.Rollback()
	var receiptRaw string
	if err = tx.QueryRow(ctx, `SELECT receipt_json FROM goal_commands WHERE receipt_id=? AND goal_id=?`, string(snapshot.CompletionReceiptID), string(snapshot.GoalID)).Scan(&receiptRaw); err != nil {
		return seam.GoalAccountingSnapshot{}, err
	}
	var receipt seam.GoalReceipt
	if err = json.Unmarshal([]byte(receiptRaw), &receipt); err != nil {
		return seam.GoalAccountingSnapshot{}, fmt.Errorf("goals: completion receipt is invalid: %w", err)
	}
	if receipt.Action != seam.GoalComplete || receipt.ReceiptID != snapshot.CompletionReceiptID || receipt.Revision != snapshot.GoalRevision {
		return seam.GoalAccountingSnapshot{}, fmt.Errorf("goals: accounting snapshot does not match exact completion receipt")
	}
	var oldRaw string
	err = tx.QueryRow(ctx, `SELECT snapshot_json FROM goal_completion_accounting_snapshots WHERE completion_receipt_id=? AND evidence_fingerprint=?`, string(snapshot.CompletionReceiptID), snapshot.EvidenceFingerprint).Scan(&oldRaw)
	if err == nil {
		var old seam.GoalAccountingSnapshot
		if err = json.Unmarshal([]byte(oldRaw), &old); err != nil {
			return seam.GoalAccountingSnapshot{}, err
		}
		if old.State == "settled" && snapshot.State == "provisional" {
			return old, tx.Commit()
		}
		return old, tx.Commit()
	}
	if err != sql.ErrNoRows {
		return seam.GoalAccountingSnapshot{}, err
	}
	if snapshot.SnapshotID == "" {
		snapshot.SnapshotID = seam.NewOpaqueID()
	}
	if snapshot.CreatedAt.IsZero() {
		snapshot.CreatedAt = time.Now().UTC()
	}
	if snapshot.Accounting.Attempts == nil {
		snapshot.Accounting.Attempts = []seam.GoalAttemptAccounting{}
	}
	if snapshot.Accounting.RoleTotals == nil {
		snapshot.Accounting.RoleTotals = []seam.GoalRoleAccounting{}
	}
	if snapshot.Accounting.Breakdowns == nil {
		snapshot.Accounting.Breakdowns = []seam.GoalIdentityAccounting{}
	}
	if snapshot.Accounting.Spend == nil {
		snapshot.Accounting.Spend = []seam.GoalSpendAccounting{}
	}
	if snapshot.Accounting.UnallocatedAttemptIDs == nil {
		snapshot.Accounting.UnallocatedAttemptIDs = []seam.OpaqueID{}
	}
	var previous string
	err = tx.QueryRow(ctx, `SELECT snapshot_id FROM goal_completion_accounting_snapshots WHERE completion_receipt_id=? ORDER BY created_at DESC,snapshot_id DESC LIMIT 1`, string(snapshot.CompletionReceiptID)).Scan(&previous)
	if err != nil && err != sql.ErrNoRows {
		return seam.GoalAccountingSnapshot{}, err
	}
	if previous != "" {
		snapshot.PreviousSnapshotID = seam.OpaqueID(previous)
	}
	accountingJSON, err := json.Marshal(snapshot.Accounting)
	if err != nil {
		return seam.GoalAccountingSnapshot{}, err
	}
	snapshotJSON, err := json.Marshal(snapshot)
	if err != nil {
		return seam.GoalAccountingSnapshot{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO goal_completion_accounting_snapshots(snapshot_id,goal_id,completion_receipt_id,goal_revision,evidence_fingerprint,previous_snapshot_id,state,reason,created_at,accounting_json,snapshot_json) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		string(snapshot.SnapshotID), string(snapshot.GoalID), string(snapshot.CompletionReceiptID), snapshot.GoalRevision, snapshot.EvidenceFingerprint,
		string(snapshot.PreviousSnapshotID), snapshot.State, snapshot.Reason, snapshot.CreatedAt.UTC().Format(time.RFC3339Nano), string(accountingJSON), string(snapshotJSON)); err != nil {
		return seam.GoalAccountingSnapshot{}, err
	}
	if err = tx.Commit(); err != nil {
		return seam.GoalAccountingSnapshot{}, err
	}
	return snapshot, nil
}

func (s *Store) CompletionReceipt(ctx context.Context, principal, goal, receipt seam.OpaqueID) (seam.GoalReceipt, error) {
	if s == nil || s.ledger == nil || principal == "" || goal == "" || receipt == "" {
		return seam.GoalReceipt{}, fmt.Errorf("goals: exact principal, goal, and completion receipt required")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.GoalReceipt{}, err
	}
	defer tx.Close()
	var raw string
	if err = tx.QueryRow(ctx, `SELECT receipt_json FROM goal_commands WHERE receipt_id=? AND goal_id=?`, string(receipt), string(goal)).Scan(&raw); err != nil {
		return seam.GoalReceipt{}, err
	}
	var owner string
	if err = tx.QueryRow(ctx, `SELECT principal_id FROM goals WHERE goal_id=?`, string(goal)).Scan(&owner); err != nil {
		return seam.GoalReceipt{}, err
	}
	if owner != string(principal) {
		return seam.GoalReceipt{}, fmt.Errorf("goals: completion receipt is outside caller scope")
	}
	var view seam.GoalReceipt
	if err = json.Unmarshal([]byte(raw), &view); err != nil {
		return seam.GoalReceipt{}, fmt.Errorf("goals: completion receipt is invalid: %w", err)
	}
	if view.Action != seam.GoalComplete || view.ReceiptID != receipt {
		return seam.GoalReceipt{}, fmt.Errorf("goals: exact receipt is not a completion receipt")
	}
	return view, nil
}

func (s *Store) loadCompletionAccounting(ctx context.Context, tx *ledger.ReadTx, view *seam.GoalView) error {
	rows, err := tx.Query(ctx, `SELECT snapshot_json FROM goal_completion_accounting_snapshots WHERE goal_id=? ORDER BY created_at,snapshot_id`, string(view.GoalID))
	if err != nil {
		return err
	}
	defer rows.Close()
	view.CompletionAccounting = make([]seam.GoalAccountingSnapshot, 0)
	for rows.Next() {
		var raw string
		var item seam.GoalAccountingSnapshot
		if err = rows.Scan(&raw); err != nil {
			return err
		}
		if err = json.Unmarshal([]byte(raw), &item); err != nil {
			return err
		}
		view.CompletionAccounting = append(view.CompletionAccounting, item)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if n := len(view.CompletionAccounting); n > 0 {
		view.Accounting = &view.CompletionAccounting[n-1].Accounting
	}
	return nil
}
