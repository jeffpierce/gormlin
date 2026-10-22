package message

import (
	"context"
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
	cmd, replay, err := admission.Prepare(ctx)
	if err != nil {
		return seam.WorkSendResult{}, err
	}
	if replay != nil {
		return seam.WorkSendResult{Accepted: *replay, Replayed: true}, nil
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
	accepted, replayed, err := a.send(ctx, cmd, sink, func(ctx context.Context, cmd seam.SendCommand, accepted seam.Accepted) (*seam.Accepted, error) {
		return admission.BeginWorkDispatch(ctx, cmd, accepted)
	}, func(ctx context.Context, cmd seam.SendCommand, accepted seam.Accepted, outcome seam.Outcome) (*seam.WorkAdmissionDecision, *seam.Accepted, error) {
		return admission.RecordWorkDecision(ctx, cmd, accepted, outcome)
	})
	return seam.WorkSendResult{Accepted: accepted, Replayed: replayed}, err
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
