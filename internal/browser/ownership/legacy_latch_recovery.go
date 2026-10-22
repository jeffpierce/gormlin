package ownership

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// SettingsForStartup repairs only the old, receipt-proven idle-expiry bug.
// The settings read, proof scan, recovery receipt and grant update share one
// writer transaction so a later explicit revocation always wins.
func (s *Store) SettingsForStartup(ctx context.Context, target string, generation uint64, operator seam.SurfaceEndpoint) (bool, time.Time, bool, string, error) {
	if s == nil || target == "" || generation == 0 {
		return false, time.Time{}, false, "invalid_startup_target_or_generation", fmt.Errorf("browser ownership: invalid startup target or generation")
	}
	if _, err := newRegistry(operator); err != nil {
		return false, time.Time{}, false, "invalid_startup_operator", err
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return false, time.Time{}, false, "", err
	}
	defer tx.Rollback()
	var enabled int
	var stamp string
	if err = tx.QueryRow(ctx, `SELECT auto_acquire,eligible_after FROM browser_ownership_settings WHERE singleton=1`).Scan(&enabled, &stamp); err != nil {
		return false, time.Time{}, false, "", err
	}
	var after time.Time
	if stamp != "" {
		after, err = time.Parse(time.RFC3339Nano, stamp)
		if err != nil {
			return false, time.Time{}, false, "", err
		}
	}
	if enabled == 1 {
		return true, after, false, "", tx.Commit()
	}
	candidate, cause, err := legacyIdleExpiryCause(ctx, tx)
	if err != nil || candidate == nil {
		return false, after, false, cause, commitOrError(tx, err)
	}
	recoveredAt := time.Now().UTC()
	before := seam.BrowserOwnership{Revision: 1, State: "human", AutoAcquire: false, Cause: "legacy_latch_recovery_pending"}
	afterState := before
	afterState.AutoAcquire = true
	afterState.Cause = "legacy_idle_grant_recovered"
	afterState.ChangedAt = &recoveredAt
	receipt := seam.BrowserOwnershipReceipt{
		ReceiptID: seam.NewOpaqueID(), RecoveryOfReceiptID: candidate.ReceiptID,
		OperationID: seam.NewOpaqueID(), ParentOperationID: candidate.ParentOperationID,
		TargetID: target, Generation: generation, Operator: operator,
		Before: before, After: afterState, Cause: "legacy_idle_grant_recovered", CreatedAt: recoveredAt,
	}
	receipt.After.ReceiptID = receipt.ReceiptID
	raw, err := json.Marshal(receipt)
	if err != nil {
		return false, after, false, "", err
	}
	if len(raw) > 32768 {
		return false, after, false, "", fmt.Errorf("browser ownership: oversized legacy latch recovery receipt")
	}
	if _, err = tx.Exec(ctx, `INSERT INTO browser_ownership_receipts VALUES(?,?,?,?,?,?,?,?)`, string(receipt.ReceiptID), string(receipt.OperationID), string(receipt.ParentOperationID), receipt.TargetID, receipt.Generation, receipt.Cause, recoveredAt.Format(time.RFC3339Nano), string(raw)); err != nil {
		return false, after, false, "", err
	}
	if _, err = tx.Exec(ctx, `UPDATE browser_ownership_settings SET auto_acquire=1,eligible_after=? WHERE singleton=1`, recoveredAt.Format(time.RFC3339Nano)); err != nil {
		return false, after, false, "", err
	}
	if err = tx.Commit(); err != nil {
		return false, after, false, "", err
	}
	return true, recoveredAt, true, "", nil
}

func commitOrError(tx interface{ Commit() error }, err error) error {
	if err != nil {
		return err
	}
	return tx.Commit()
}

func legacyIdleExpiryCause(ctx context.Context, tx interface {
	Query(context.Context, string, ...any) (*sql.Rows, error)
}) (*seam.BrowserOwnershipReceipt, string, error) {
	rows, err := tx.Query(ctx, `SELECT receipt_id,cause,created_at,payload_json FROM browser_ownership_receipts ORDER BY rowid DESC`)
	if err != nil {
		return nil, "ownership_latch_evidence_unavailable", err
	}
	defer rows.Close()
	for rows.Next() {
		var id, cause, createdAt, raw string
		if err = rows.Scan(&id, &cause, &createdAt, &raw); err != nil {
			return nil, "ownership_latch_evidence_unavailable", err
		}
		var r seam.BrowserOwnershipReceipt
		storedAt, parseErr := time.Parse(time.RFC3339Nano, createdAt)
		if err = json.Unmarshal([]byte(raw), &r); err != nil || string(r.ReceiptID) != id || r.Cause != cause || parseErr != nil || !r.CreatedAt.Equal(storedAt) {
			return nil, "ownership_latch_evidence_unavailable", nil
		}
		before, after := r.Before.AutoAcquire, r.After.AutoAcquire
		switch cause {
		case "lease_expired_requested":
			if before && !after {
				if r.Before.State != "agent" || r.Before.Owner == nil || r.After.State != "transition" || r.After.Owner != nil || r.After.PreviousOwner == nil || r.ParentOperationID != r.Before.Owner.OperationID || r.After.PreviousOwner.OperationID != r.Before.Owner.OperationID {
					return nil, "ownership_latch_evidence_ambiguous", nil
				}
				return &r, "", nil
			}
			if !before && !after {
				continue
			}
			return nil, "ownership_latch_evidence_ambiguous", nil
		case "take_wheel", "stop_agent", "take_wheel_requested", "stop_agent_requested", "native_or_receipt_failure":
			return nil, cause, nil
		case "new_requests_allowed":
			return nil, "new_requests_allowed", nil
		case "operation_ended_requested", "owner_surface_withdrawn_requested":
			if before == after {
				continue
			}
			return nil, "ownership_latch_evidence_ambiguous", nil
		case "host_started", "host_started_after_legacy_idle_grant_recovery",
			"acquiring", "acquired", "renewed", "resuming", "resumed",
			"operation_ended", "owner_surface_withdrawn", "lease_expired",
			"resume_operation_ended", "legacy_idle_grant_recovered",
			"manual_latch_preserved_ownership_latch_evidence_unavailable",
			"manual_latch_preserved_ownership_latch_evidence_ambiguous",
			"manual_latch_preserved_take_wheel", "manual_latch_preserved_stop_agent",
			"manual_latch_preserved_take_wheel_requested", "manual_latch_preserved_stop_agent_requested",
			"manual_latch_preserved_native_or_receipt_failure", "manual_latch_preserved_new_requests_allowed":
			if before == after {
				continue
			}
			return nil, "ownership_latch_evidence_ambiguous", nil
		default:
			return nil, "ownership_latch_evidence_ambiguous", nil
		}
	}
	if err = rows.Err(); err != nil {
		return nil, "ownership_latch_evidence_unavailable", err
	}
	return nil, "ownership_latch_evidence_unavailable", nil
}
