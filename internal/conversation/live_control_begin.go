package conversation

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Begin records one intent for a running operation. A command identity is
// used once.
func (s *Store) Begin(ctx context.Context, req seam.LiveControlBegin) (out seam.LiveControlCommand, err error) {
	if err = validateLiveControlRequest(req); err != nil {
		return out, err
	}
	if err = authorizeLiveControlActor(ctx, req.Actor); err != nil {
		return seam.LiveControlCommand{}, err
	}
	f := s.flight()
	f.mu.Lock()
	_, used := f.live[req.CommandID]
	f.mu.Unlock()
	if used {
		return seam.LiveControlCommand{}, admissionConflict("live_control_command_used", "This command identity already belongs to a live control.")
	}
	// Stop names an accepted operation, while the submitted provider-attempt
	// snapshot may already have advanced. The message owner resolves and
	// qualifies the current target before effect reservation.
	var qualificationErr error
	if req.Action != seam.LiveControlStop {
		_, qualificationErr = s.qualifyLiveControlTarget(ctx, req.Target)
	}
	if qualificationErr != nil {
		var typed seam.TypedError
		if !errors.As(qualificationErr, &typed) {
			return out, qualificationErr
		}
	}
	now := time.Now().UTC()
	out = seam.LiveControlCommand{CommandID: req.CommandID, ReceiptID: seam.NewOpaqueID(), OperationID: seam.NewOpaqueID(), TraceID: seam.NewOpaqueID(),
		Action: req.Action, Text: req.Text, Waiter: req.Waiter, Actor: req.Actor, OriginalActor: req.Actor, Target: req.Target,
		State: seam.LiveControlIntentRecorded, CreatedAt: now, UpdatedAt: now}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, used = f.live[req.CommandID]; used {
		return seam.LiveControlCommand{}, admissionConflict("live_control_command_used", "This command identity already belongs to a live control.")
	}
	rec := &liveRecord{cmd: out, principal: req.Actor.PrincipalID}
	rec.addTransition(out, "", out.State, "intent_recorded", nil)
	f.live[req.CommandID] = rec
	s.log.Info("conversation.live_control.begun", "module", "conversation", "command_id", out.CommandID, "operation_id", req.Target.OperationID,
		"action", req.Action, "state", out.State)
	if qualificationErr != nil {
		s.refuseLiveLocked(rec, admissionErrorCause(qualificationErr))
		out = rec.cmd
	}
	return out, nil
}
