package conversation

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// AuthorizeControl is the one check on who may control an operation: the actor
// must be a valid GUI endpoint, or an AI caller whose own tool call is on
// record. It does not compare the operation's current state, so a Stop or
// Detach is never refused because something moved. known reports whether the
// accepted operation is on record, which lets a no-op say "already over"
// rather than "not found".
func (s *Store) AuthorizeControl(ctx context.Context, actor seam.LiveControlActor, operation seam.OpaqueID) (known bool, err error) {
	if !boundedIdentity(string(operation), 512) {
		return false, admissionProtocol("live_control_identity", "The operation to control is missing or invalid.")
	}
	if err = authorizeLiveControlActor(ctx, actor); err != nil {
		return false, err
	}
	intent, ok := dispatchIntentFor(string(operation))
	return ok && intent.Accepted.OperationID == operation, nil
}

// Record keeps a finished control for audit and history. It runs after the
// effect and never gates it. A command identity already on record is left
// as it is: a retry of the same control is not an error.
func (s *Store) Record(_ context.Context, command seam.LiveControlCommand) error {
	if !boundedIdentity(string(command.CommandID), 512) {
		return admissionProtocol("live_control_identity", "The live-control command identity is invalid.")
	}
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, used := f.live[command.CommandID]; used {
		s.log.Info("conversation.live_control.record_repeated", "module", "conversation", "command_id", command.CommandID,
			"operation_id", command.Target.OperationID, "action", command.Action, "effect", "the first record stands")
		return nil
	}
	if f.live == nil {
		f.live = make(map[seam.OpaqueID]*liveRecord)
	}
	if command.UpdatedAt.IsZero() {
		command.UpdatedAt = time.Now().UTC()
	}
	rec := &liveRecord{cmd: command, principal: command.Actor.PrincipalID}
	rec.addTransition(command, "", command.State, "recorded_after_effect", command.Result)
	f.live[command.CommandID] = rec
	s.log.Info("conversation.live_control.recorded", "module", "conversation", "command_id", command.CommandID,
		"operation_id", command.Target.OperationID, "action", command.Action, "state", command.State)
	return nil
}
