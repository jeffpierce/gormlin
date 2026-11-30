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
//
// Every return writes one message.turn event: the turn send opens, the
// original operation's turn when a retry hands the retained work on, or
// endWorkEntry for a refusal, a replay, or a retry that did not hand off.
func (a *Authority) SendWork(ctx context.Context, admission seam.WorkDispatchAdmission, sink Sink) (res seam.WorkSendResult, err error) {
	if a == nil {
		return seam.WorkSendResult{}, workRefusal("work_capability_invalid", "the work dispatch capability is not owned by this authority")
	}
	var cmd seam.SendCommand
	stage, owned := "work_capability", false
	ctx, _ = seam.WithWorkDecisionSaves(ctx) // a replay that saved a pending decision says so
	defer func() {
		if !owned {
			a.endWorkEntry(ctx, cmd, stage, res, err)
		}
	}()
	if isNilWorkValue(admission) || !admission.MatchesStores(a.store, a.journal) {
		return seam.WorkSendResult{}, workRefusal("work_capability_invalid", "the work dispatch capability is not owned by this authority")
	}
	stage = "work_prepare"
	cmd, replay, err := admission.Prepare(ctx)
	ctx = withWorkTraceParent(ctx, admission)
	if err != nil {
		var pending *seam.WorkAdmissionUnsettledError
		if errors.As(err, &pending) {
			res, owned, err = a.retryPendingWork(ctx, admission, pending) // a handed-off retry is the retained turn's
			return res, err
		}
		return seam.WorkSendResult{}, err
	}
	if replay != nil {
		res, owned, err = a.replayPreparedWork(ctx, admission, replay)
		return res, err
	}
	stage = "work_dependencies"
	if isNilWorkValue(a.runtime) || isNilWorkValue(a.journal) || isNilWorkValue(a.usageStore) {
		return seam.WorkSendResult{}, workRefusal("work_dependencies_missing", "fresh work dispatch requires runtime, journal, and usage authority")
	}
	stage = "work_provenance"
	if cmd.Origin == nil || cmd.Origin.Work == nil || cmd.Origin.Work.WorkOriginID == "" {
		return seam.WorkSendResult{}, workRefusal("work_provenance_missing", "the prepared work command has no accepted work provenance")
	}
	stage = "work_sink"
	if sink == nil || isNilWorkValue(sink) {
		return seam.WorkSendResult{}, workRefusal("work_sink_missing", "fresh work dispatch requires a sink")
	}
	stage = "work_reservation"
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
						res, owned, err = a.retryPendingWork(ctx, admission, pending)
						return res, err
					}
					return seam.WorkSendResult{}, replayErr
				}
				if again != nil {
					res, owned, err = a.replayPreparedWork(ctx, admission, again)
					return res, err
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
	owned = true // send opens the turn from here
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

// replayPreparedWork reports handedOff when a retry carried the retained
// work on; otherwise the caller writes the replay's own turn event.
func (a *Authority) replayPreparedWork(ctx context.Context, admission seam.WorkDispatchAdmission, replay *seam.Accepted) (res seam.WorkSendResult, handedOff bool, err error) {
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
		return seam.WorkSendResult{Accepted: *replay, SavedPendingDecision: true}, false, nil
	}
	return seam.WorkSendResult{Accepted: *replay, Replayed: true}, false, nil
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
