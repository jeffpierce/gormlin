package conversation

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Reserve moves the exact command to its effect reservation. It is
// independent from usage MarkEffect and only reserves the current target.
func (s *Store) Reserve(ctx context.Context, actor seam.LiveControlActor, commandID seam.OpaqueID, expected seam.LiveControlTarget) (out seam.LiveControlReservation, err error) {
	if err = authorizeLiveControlActor(ctx, actor); err != nil {
		return out, err
	}
	f := s.flight()
	f.mu.Lock()
	command, err := f.loadLiveLocked(actor, commandID)
	f.mu.Unlock()
	if errors.Is(err, errNotFound) {
		return out, admissionProtocol("live_control_missing", "The live-control command was not found.")
	}
	if err != nil {
		return out, err
	}
	if command.State != seam.LiveControlIntentRecorded {
		return out, admissionConflict("live_control_state", "The live-control command is not reservable.")
	}
	if command.Action == seam.LiveControlStop && !seam.SameLiveStopOwner(command.Target, expected) {
		f.mu.Lock()
		if rec := f.live[commandID]; rec != nil && rec.cmd.State == seam.LiveControlIntentRecorded {
			_ = s.refuseLiveLocked(rec, "live_control_stop_owner")
		}
		f.mu.Unlock()
		return out, admissionConflict("live_control_stop_owner", "The current worker does not match the accepted Stop operation.")
	}
	if _, err = s.qualifyLiveControlTarget(ctx, expected); err != nil {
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
