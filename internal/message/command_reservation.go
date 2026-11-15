package message

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type messageReservationKey struct{}
type inboxStartReservationKey struct{}
type messageReservationState struct {
	reservation seam.MessageCommandReservation
	operation   seam.OpaqueID
}

func withInboxStartReservation(ctx context.Context, hold seam.InboxStartHold) context.Context {
	return context.WithValue(ctx, inboxStartReservationKey{}, hold)
}

func bindMessageOwners(ctx context.Context, operation seam.OpaqueID) error {
	hold, _ := ctx.Value(inboxStartReservationKey{}).(seam.InboxStartHold)
	if hold != nil {
		if err := hold.BindOperation(operation); err != nil {
			return err
		}
	}
	state, _ := ctx.Value(messageReservationKey{}).(*messageReservationState)
	if state != nil && state.reservation != nil {
		state.operation = operation
		return state.reservation.BindOperation(operation)
	}
	return nil
}

func withMessageReservation(ctx context.Context, state *messageReservationState) context.Context {
	return context.WithValue(ctx, messageReservationKey{}, state)
}

func markMessageReservation(ctx context.Context, operation seam.OpaqueID) error {
	hold, _ := ctx.Value(inboxStartReservationKey{}).(seam.InboxStartHold)
	if hold != nil {
		if err := hold.MarkPossibleEffect(operation); err != nil {
			return err
		}
	}
	state, _ := ctx.Value(messageReservationKey{}).(*messageReservationState)
	if state == nil || state.reservation == nil {
		return nil
	}
	return state.reservation.MarkPossibleEffect(operation)
}

// A cleanup failure must never replace the original callback panic.
func finishMessageReservation(reservation seam.MessageCommandReservation, completed *bool) {
	prior := recover()
	var cleanupPanic any
	func() {
		defer func() { cleanupPanic = recover() }()
		reservation.Finish(*completed)
	}()
	if prior != nil {
		panic(prior)
	}
	if cleanupPanic != nil {
		panic(cleanupPanic)
	}
}
