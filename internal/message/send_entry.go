package message

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Send validates and appends an operation to the command FIFO. Provider
// dispatch runs afterward; the command type cannot carry credentials. A send
// that takes a second or longer logs how long each stage took.
func (a *Authority) Send(ctx context.Context, cmd seam.SendCommand, sink Sink) (seam.Accepted, error) {
	ctx, stages := withAcceptStages(ctx)
	accepted, err := a.sendEntry(ctx, cmd, sink)
	stages.report(a.log, cmd, accepted, err)
	return accepted, err
}

// sendEntry is the one path a send takes, queued input included: the batch is
// claimed by the admission of the turn it starts, and a send that is not
// accepted is that turn's failure. Nothing is held for a later check.
func (a *Authority) sendEntry(ctx context.Context, cmd seam.SendCommand, sink Sink) (seam.Accepted, error) {
	admit := func(ctx context.Context, cmd seam.SendCommand, accepted seam.Accepted) (*seam.Accepted, error) {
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
			// Refused before send: the fence holds (no operation, route, sink
			// record or durable write), but the refusal is still the turn's.
			a.endReservationRefusal(ctx, cmd, err)
			return seam.Accepted{}, err
		}
		if reservation != nil {
			completed := false
			defer finishMessageReservation(reservation, &completed)
			state := &messageReservationState{reservation: reservation}
			accepted, sendErr := a.send(withMessageReservation(reservedCtx, state), cmd, sink, admit, nil)
			completed = accepted.State == seam.AcceptanceAccepted && accepted.ReceiptID != ""
			return accepted, sendErr
		}
	}
	return a.send(ctx, cmd, sink, admit, nil)
}
