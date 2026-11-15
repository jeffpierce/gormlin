package message

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Send validates and appends an operation to the command FIFO. Provider
// dispatch runs afterward; the command type cannot carry credentials.
func (a *Authority) Send(ctx context.Context, cmd seam.SendCommand, sink Sink) (seam.Accepted, error) {
	hold, _ := ctx.Value(inboxStartReservationKey{}).(seam.InboxStartHold)
	admit := func(ctx context.Context, cmd seam.SendCommand, accepted seam.Accepted) (result *seam.Accepted, err error) {
		if hold != nil {
			defer func() {
				if value := recover(); value != nil {
					panic(retainedGUIPanic{value: value, accepted: accepted})
				}
			}()
		}
		if a.journal == nil {
			return nil, nil
		}
		return nil, a.journal.BeginDispatch(ctx, cmd, accepted)
	}
	if owner, ok := a.store.(interface {
		ReserveMessageCommand(context.Context, seam.SendCommand) (context.Context, seam.MessageCommandReservation, error)
	}); ok {
		reservedCtx, reservation, err := owner.ReserveMessageCommand(ctx, cmd)
		if err != nil {
			if hold != nil {
				_ = hold.ReleaseBeforeEffect()
			}
			return seam.Accepted{}, err
		}
		if reservation != nil {
			completed := false
			defer finishMessageReservation(reservation, &completed)
			state := &messageReservationState{reservation: reservation}
			accepted, sendErr := a.send(withMessageReservation(reservedCtx, state), cmd, sink, admit, nil)
			completed = accepted.State == seam.AcceptanceAccepted && accepted.ReceiptID != ""
			if hold != nil && !completed {
				if state.operation == "" || reservation.EffectState(state.operation) == "no_effect" {
					if err := hold.ReleaseBeforeEffect(); err == nil {
						return accepted, sendErr
					}
				}
				if state.operation != "" {
					_ = hold.MarkUncertain(state.operation)
				}
				cause := sendErr
				if cause == nil && accepted.Error != nil {
					cause = *accepted.Error
				}
				if cause == nil {
					cause = workRefusal("inbox_start_unresolved", "The queued batch's admission could not be verified.")
				}
				return seam.Accepted{}, &seam.InboxStartAdmissionUnsettledError{OperationID: state.operation, Cause: cause}
			}
			return accepted, sendErr
		}
	}
	if hold != nil {
		_ = hold.ReleaseBeforeEffect()
		return seam.Accepted{}, workRefusal("inbox_start_owner_missing", "The queued batch's admission owner is unavailable.")
	}
	return a.send(ctx, cmd, sink, admit, nil)
}
