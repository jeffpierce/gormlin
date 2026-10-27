package conversation

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Begin records one intent for a running operation. A command identity is
// used once: a second Begin with the same identity is refused, not replayed.
func (s *Store) Begin(ctx context.Context, req seam.LiveControlBegin) (out seam.LiveControlCommand, err error) {
	if err = validateLiveControlRequest(req); err != nil {
		return out, err
	}
	digest, err := liveControlDigest(req)
	if err != nil {
		return out, err
	}
	if err = validateLiveControlActorTx(ctx, nil, req.Actor); err != nil {
		return seam.LiveControlCommand{}, err
	}
	f := s.flight()
	f.mu.Lock()
	_, used := f.live[req.CommandID]
	f.mu.Unlock()
	if used {
		return seam.LiveControlCommand{}, admissionConflict("live_control_command_used", "This command identity already belongs to a live control.")
	}
	if req.Actor.PrincipalID != req.Target.PrincipalID {
		return out, admissionProtocol("live_control_principal", "The target belongs to another principal.")
	}
	qualificationErr := s.qualifyLiveControlTargetTx(ctx, nil, req.Actor, req.Target)
	if qualificationErr != nil {
		var typed seam.TypedError
		if !errors.As(qualificationErr, &typed) {
			return out, qualificationErr
		}
	}
	now := time.Now().UTC()
	out = seam.LiveControlCommand{CommandID: req.CommandID, ReceiptID: seam.NewOpaqueID(), OperationID: seam.NewOpaqueID(), TraceID: seam.NewOpaqueID(), Digest: digest,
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
