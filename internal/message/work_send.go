package message

import (
	"context"
	"errors"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// SendWork prepares the trusted origin before entering the common Send
// lifecycle. Prepare therefore remains the replay fence: a replay never
// selects a provider, acquires a lease, reserves local work, or emits a sink
// record.
func (a *Authority) SendWork(ctx context.Context, admission seam.WorkDispatchAdmission, sink Sink) (seam.WorkSendResult, error) {
	if a == nil || isNilWorkValue(admission) || !admission.MatchesStores(a.store, a.journal) {
		return seam.WorkSendResult{}, workRefusal("work_capability_invalid", "the work dispatch capability is not owned by this authority")
	}
	ctx, _ = seam.WithWorkDecisionSaves(ctx) // a replay that saved a pending decision says so
	cmd, replay, err := admission.Prepare(ctx)
	if err != nil {
		var pending *seam.WorkAdmissionUnsettledError
		if errors.As(err, &pending) {
			return a.retryPendingWork(ctx, admission, pending)
		}
		return seam.WorkSendResult{}, err
	}
	if replay != nil {
		return a.replayPreparedWork(ctx, admission, replay)
	}
	if isNilWorkValue(a.runtime) || isNilWorkValue(a.journal) || isNilWorkValue(a.usageStore) {
		return seam.WorkSendResult{}, workRefusal("work_dependencies_missing", "fresh work dispatch requires runtime, journal, and usage authority")
	}
	if cmd.Origin == nil || cmd.Origin.Work == nil || cmd.Origin.Work.WorkOriginID == "" {
		return seam.WorkSendResult{}, workRefusal("work_provenance_missing", "the prepared work command has no accepted work provenance")
	}
	if sink == nil || isNilWorkValue(sink) {
		return seam.WorkSendResult{}, workRefusal("work_sink_missing", "fresh work dispatch requires a sink")
	}
	var reservation seam.MessageCommandReservation
	if owner, ok := admission.(interface {
		ReserveWorkCommand(context.Context) (context.Context, seam.MessageCommandReservation, error)
	}); ok {
		var reserveErr error
		ctx, reservation, reserveErr = owner.ReserveWorkCommand(ctx)
		if reserveErr != nil {
			var ready *seam.WorkCommandReplayReadyError
			if errors.As(reserveErr, &ready) {
				_, again, replayErr := admission.Prepare(ctx)
				if replayErr != nil {
					var pending *seam.WorkAdmissionUnsettledError
					if errors.As(replayErr, &pending) {
						return a.retryPendingWork(ctx, admission, pending)
					}
					return seam.WorkSendResult{}, replayErr
				}
				if again != nil {
					return a.replayPreparedWork(ctx, admission, again)
				}
				return seam.WorkSendResult{}, workRefusal("work_replay_unavailable", "The original work command could not be verified for replay.")
			}
			return seam.WorkSendResult{}, reserveErr
		}
	}
	completed := false
	if reservation != nil {
		ctx = withMessageReservation(ctx, &messageReservationState{reservation: reservation})
		defer finishMessageReservation(reservation, &completed)
	}
	retainedCall := &retainedWorkCall{}
	ctx = context.WithValue(ctx, retainedWorkCallKey{}, retainedCall)
	replayed := false // the conversation store answered with a decision it had already saved
	accepted, err := a.send(ctx, cmd, sink, func(ctx context.Context, cmd seam.SendCommand, accepted seam.Accepted) (existing *seam.Accepted, err error) {
		defer func() { replayed = replayed || existing != nil }()
		if retained, ok := admission.(retainedWorkOwner); ok {
			retainedCall.owner = retained
			return a.beginRetainedWork(ctx, retained, cmd, accepted, func(stopCtx context.Context, cause seam.WorkStopCause) (seam.CancelOutcome, error) {
				return a.CancelWithCause(stopCtx, accepted.OperationID, CancellationCause(cause))
			})
		}
		if controlled, ok := admission.(seam.WorkDispatchAdmissionWithStop); ok {
			return controlled.BeginWorkDispatchWithStop(ctx, cmd, accepted, func(stopCtx context.Context, cause seam.WorkStopCause) (seam.CancelOutcome, error) {
				return a.CancelWithCause(stopCtx, accepted.OperationID, CancellationCause(cause))
			})
		}
		return admission.BeginWorkDispatch(ctx, cmd, accepted)
	}, func(ctx context.Context, cmd seam.SendCommand, accepted seam.Accepted, outcome seam.Outcome) (*seam.WorkAdmissionDecision, *seam.Accepted, error) {
		decision, existing, err := admission.RecordWorkDecision(ctx, cmd, accepted, outcome)
		replayed = replayed || existing != nil || (decision != nil && decision.Observation.Envelope.OperationID != accepted.Envelope.OperationID)
		return decision, existing, err
	})
	completed = accepted.State == seam.AcceptanceAccepted && accepted.ReceiptID != ""
	return seam.WorkSendResult{Accepted: accepted, Replayed: replayed}, err
}

func (a *Authority) replayPreparedWork(ctx context.Context, admission seam.WorkDispatchAdmission, replay *seam.Accepted) (seam.WorkSendResult, error) {
	// A durable replay can become visible before the original message owner
	// has finished its retained local handoff.
	a.mu.Lock()
	op := a.inFlight[replay.OperationID]
	held := op != nil && op.pendingWork != nil
	a.mu.Unlock()
	if held {
		return a.retryPendingWork(ctx, admission, &seam.WorkAdmissionUnsettledError{OperationID: replay.OperationID, Cause: errors.New("the original work handoff is still settling")})
	}
	// Prepare finishing a decision an earlier call left pending saved it here:
	// that is this send's write, not a replay of one.
	if _, saved := seam.WorkDecisionSavesFrom(ctx).SavedFor(replay.OperationID); saved {
		return seam.WorkSendResult{Accepted: *replay, SavedPendingDecision: true}, nil
	}
	return seam.WorkSendResult{Accepted: *replay, Replayed: true}, nil
}

func isNilWorkValue(value any) bool {
	if value == nil {
		return true
	}
	v := reflect.ValueOf(value)
	switch v.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Ptr, reflect.Slice:
		return v.IsNil()
	default:
		return false
	}
}

func workRefusal(kind, message string) error {
	return seam.TypedError{Code: seam.CodeProtocolUnqualified, Phase: seam.PhaseValidation,
		Retryability: seam.RetryNever, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
		Presentation: seam.PresentationPolicyHold, Message: message,
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/message", Type: kind}}
}

func workParentOperation(cmd seam.SendCommand) *seam.OpaqueID {
	if cmd.Origin != nil && cmd.Origin.Work != nil && cmd.Origin.Work.OriginOperationID != "" {
		id := cmd.Origin.Work.OriginOperationID
		return &id
	}
	return nil
}
