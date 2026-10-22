package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func finishInboxControlTx(ctx context.Context, tx *ledger.WriteTx, item seam.InboxItem) error {
	var principal string
	err := tx.QueryRow(ctx, "SELECT principal_id FROM live_control_commands WHERE command_id=?", item.ItemID).Scan(&principal)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	command, err := loadLiveControlTx(ctx, tx, seam.LiveControlActor{PrincipalID: seam.OpaqueID(principal)}, item.ItemID)
	if err != nil {
		return err
	}
	state := seam.LiveControlQueued
	result := seam.LiveControlResult{Target: command.Target, Reason: "conversation_inbox_" + item.State, FinishedAt: time.Now().UTC()}
	switch item.State {
	case "delivered":
		state = seam.LiveControlDelivered
		result.RequestHandedOff = true
	case "failed":
		state = seam.LiveControlRefused
		result.NoEffect = item.Cause != "provider_handoff_uncertain"
		if !result.NoEffect {
			state = seam.LiveControlUncertain
		}
		result.Reason = item.Cause
	case "removed":
		state = seam.LiveControlRefused
		result.NoEffect = item.Cause != "provider_handoff_uncertain"
		if !result.NoEffect {
			state = seam.LiveControlUncertain
			result.Reason = "inbox_dismissed_handoff_uncertain"
		}
	case "pending":
	default:
		return nil
	}
	result.State = state
	var attempt seam.OpaqueID
	if err = tx.QueryRow(ctx, "SELECT delivery_attempt_id FROM conversation_inbox WHERE item_id=?", item.ItemID).Scan(&attempt); err != nil {
		return err
	}
	result.SteerDelivery = &seam.QueuedSteerDelivery{Mode: seam.SteerDeliveryQueuedBoundary, QueuedAt: item.CreatedAt, Boundary: item.Boundary, DeliveryUsageAttemptID: attempt}
	if command.Result != nil && command.Result.SteerDelivery != nil {
		old := command.Result.SteerDelivery
		result.SteerDelivery.QueueSequence = old.QueueSequence
		result.SteerDelivery.DeliveryInvocationID = old.DeliveryInvocationID
		result.SteerDelivery.SourceUsageAttemptID = old.SourceUsageAttemptID
		if result.SteerDelivery.Boundary == "" {
			result.SteerDelivery.Boundary = old.Boundary
		}
		if !old.HandedAt.IsZero() {
			result.SteerDelivery.HandedAt = old.HandedAt
			result.RequestHandedOff = true
			result.NoEffect = false
		}
	}
	if result.RequestHandedOff && result.SteerDelivery.HandedAt.IsZero() {
		result.SteerDelivery.HandedAt = result.FinishedAt
		if attempt != "" {
			var raw string
			e := tx.QueryRow(ctx, `SELECT projection_json FROM usage_attempts WHERE attempt_id=? AND operation_id=?`, attempt, item.OperationID).Scan(&raw)
			if e != nil && !errors.Is(e, sql.ErrNoRows) {
				return e
			}
			if e == nil {
				var view seam.UsageAttemptView
				if e = json.Unmarshal([]byte(raw), &view); e != nil {
					return e
				}
				if view.DispatchedAt != nil {
					result.SteerDelivery.HandedAt = *view.DispatchedAt
				}
			}
		}
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "UPDATE live_control_commands SET state=?,result_json=?,updated_at=?,handed_at=? WHERE command_id=?", state, string(raw), result.FinishedAt.Format(time.RFC3339Nano), queuedHandoffTime(result), command.CommandID)
	if err != nil {
		return err
	}
	previous := command.State
	command.State = state
	command.Result = &result
	return appendLiveControlTransition(ctx, tx, command, previous, state, result.Reason, &result)
}
