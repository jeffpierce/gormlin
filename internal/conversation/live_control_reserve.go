package conversation

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Reserve performs the durable control reservation. It is independent from
// usage MarkEffect and only reserves the exact command's current target.
func (s *Store) Reserve(ctx context.Context, actor seam.LiveControlActor, commandID seam.OpaqueID, expected seam.LiveControlTarget) (out seam.LiveControlReservation, err error) {
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = validateLiveControlActorTx(ctx, tx, actor); err != nil {
		return out, err
	}
	command, err := loadLiveControlTx(ctx, tx, actor, commandID)
	if errors.Is(err, sql.ErrNoRows) {
		return out, admissionProtocol("live_control_missing", "The live-control command was not found.")
	}
	if err != nil {
		return out, err
	}
	if command.OriginalActor.PrincipalID != actor.PrincipalID {
		return out, admissionProtocol("live_control_principal", "The live-control command belongs to another principal.")
	}
	if command.State != seam.LiveControlIntentRecorded {
		return out, admissionConflict("live_control_state", "The live-control command is not reservable.")
	}
	if !sameLiveControlTarget(command.Target, expected) {
		refusal := admissionConflict("live_control_target_changed", "The live-control target changed before reservation.")
		if err = recordLiveControlRefusal(ctx, tx, command, "target_changed_before_reservation"); err != nil {
			return out, err
		}
		if err = tx.Commit(); err != nil {
			return out, err
		}
		return out, refusal
	}
	if err = s.qualifyLiveControlTargetTx(ctx, tx, actor, expected); err != nil {
		return out, err
	}
	now := time.Now().UTC()
	result, err := tx.Exec(ctx, `UPDATE live_control_commands SET state=?,updated_at=? WHERE command_id=? AND state=?`, seam.LiveControlEffectReserved, now.Format(time.RFC3339Nano), string(commandID), seam.LiveControlIntentRecorded)
	if err != nil {
		return out, err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return out, admissionConflict("live_control_reservation_race", "The live-control command was reserved by another owner.")
	}
	command.State = seam.LiveControlEffectReserved
	command.UpdatedAt = now
	if err = appendLiveControlTransition(ctx, tx, command, seam.LiveControlIntentRecorded, seam.LiveControlEffectReserved, "effect_reserved", nil); err != nil {
		return out, err
	}
	out = seam.LiveControlReservation{CommandID: commandID, Action: command.Action, Target: command.Target, State: command.State, ReservedAt: now}
	return out, tx.Commit()
}

// BeforeEffect is the sole fresh reservation path used by the host callback.
// Repeating an already reserved command never authorizes another effect.
func (s *Store) BeforeEffect(ctx context.Context, actor seam.LiveControlActor, commandID seam.OpaqueID, expected seam.LiveControlTarget) error {
	_, err := s.Reserve(ctx, actor, commandID, expected)
	return err
}
