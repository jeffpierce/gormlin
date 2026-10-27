package conversation

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Reserve moves the exact command to its effect reservation. It is
// independent from usage MarkEffect and only reserves the current target.
func (s *Store) Reserve(ctx context.Context, actor seam.LiveControlActor, commandID seam.OpaqueID, expected seam.LiveControlTarget) (out seam.LiveControlReservation, err error) {
	if err = validateLiveControlActorTx(ctx, nil, actor); err != nil {
		return out, err
	}
	f := s.flight()
	f.mu.Lock()
	command, err := f.loadLiveLocked(actor, commandID)
	f.mu.Unlock()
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
		f.mu.Lock()
		if rec := f.live[commandID]; rec != nil {
			_ = s.refuseLiveLocked(rec, "target_changed_before_reservation")
		}
		f.mu.Unlock()
		return out, refusal
	}
	if err = s.qualifyLiveControlTargetTx(ctx, nil, actor, expected); err != nil {
		return out, err
	}
	now := time.Now().UTC()
	f.mu.Lock()
	defer f.mu.Unlock()
	rec := f.live[commandID]
	if rec == nil || rec.cmd.State != seam.LiveControlIntentRecorded {
		return out, admissionConflict("live_control_reservation_race", "The live-control command was reserved by another owner.")
	}
	rec.cmd.State, rec.cmd.UpdatedAt = seam.LiveControlEffectReserved, now
	rec.addTransition(rec.cmd, seam.LiveControlIntentRecorded, seam.LiveControlEffectReserved, "effect_reserved", nil)
	s.log.Info("conversation.live_control.reserved", "module", "conversation", "command_id", commandID, "operation_id", command.Target.OperationID)
	return seam.LiveControlReservation{CommandID: commandID, Action: command.Action, Target: command.Target, State: rec.cmd.State, ReservedAt: now}, nil
}

// BeforeEffect is the sole fresh reservation path used by the host callback.
// Repeating an already reserved command never authorizes another effect.
func (s *Store) BeforeEffect(ctx context.Context, actor seam.LiveControlActor, commandID seam.OpaqueID, expected seam.LiveControlTarget) error {
	_, err := s.Reserve(ctx, actor, commandID, expected)
	return err
}
