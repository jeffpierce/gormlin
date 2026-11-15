package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReserveWorkCommand keeps the exact work identity reserved while the message
// authority selects a route and enters admission. Its caller owns Finish.
func (w *WorkDispatch) ReserveWorkCommand(ctx context.Context) (context.Context, seam.MessageCommandReservation, error) {
	if err := w.valid(); err != nil {
		return ctx, nil, err
	}
	claim, err := reserveOwnedCommand(commandOwnerDispatch, w.command.CommandID, workCommandReservationIdentity(w.command, w.producer.identity))
	if err != nil {
		return ctx, nil, err
	}
	if claim.existing {
		// Prepare may have raced an owner that just committed. Qualify that
		// owner while holding the command reservation, before any route work.
		prior, replayErr := w.replayDecision(ctx)
		if replayErr == nil && prior == nil {
			prior, replayErr = w.replay(ctx)
		}
		claim.finish(true)
		if replayErr != nil {
			return ctx, nil, replayErr
		}
		if prior == nil {
			return ctx, nil, admissionConflict("work_command_owned", "The work command already belongs to a different retained action.")
		}
		return ctx, nil, &seam.WorkCommandReplayReadyError{}
	}
	reservedCtx := withCommandClaim(ctx, claim)
	origin, err := w.loadOrigin(reservedCtx)
	if err == nil {
		var retained *seam.Accepted
		retained, err = w.retainedWorkReplay(reservedCtx, origin)
		if err == nil && retained != nil {
			claim.finish(true)
			return ctx, nil, &seam.WorkCommandReplayReadyError{}
		}
	}
	if err != nil {
		claim.finish(true)
		return ctx, nil, err
	}
	return reservedCtx, claim, nil
}
