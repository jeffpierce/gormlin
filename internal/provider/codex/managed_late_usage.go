package codex

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/provider/codex/managedbroker"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Capture only the original attempt observer, never its sink or broker participant.
func managedLateUsage(observer seam.UsageObserver) func(context.Context, managedprocess.Event) error {
	if observer == nil {
		return nil
	}
	return func(ctx context.Context, event managedprocess.Event) error {
		late, ok := observer.(seam.LateUsageObserver)
		if !ok {
			return errors.New("managed late usage authority unavailable")
		}
		observation, err := managedLateObservation(event)
		if err != nil {
			return err
		}
		session := observation.ProviderSession
		// This event already passed exact broker ownership checks. A qualified
		// event may establish identity before the turn/start reply is delivered.
		if binding, ok := observer.(seam.NativeUsageTurnObserver); ok {
			if err := binding.ObserveNativeTurn(ctx, *session); err != nil {
				return err
			}
		}
		return late.ObserveLate(ctx, observation)
	}
}

func managedLateObservation(event managedprocess.Event) (seam.UsageObservation, error) {
	if event.Request {
		return seam.UsageObservation{}, errors.New("managed late usage cannot be a request")
	}
	method, params, ok := NormalizeNotification(event.Method, event.Params)
	if !ok || method != notifyTokenUsage {
		return seam.UsageObservation{}, errors.New("managed late usage shape unqualified")
	}
	var p tokenUsageParams
	if err := decodeNotification(params, &p); err != nil {
		return seam.UsageObservation{}, errors.New("managed late usage decode failed")
	}
	if p.ThreadID == "" || p.TurnID == "" {
		return seam.UsageObservation{}, errors.New("managed late usage identity missing")
	}
	source := method
	if p.ObservedMethod != "" {
		source = p.ObservedMethod
	}
	session := &seam.ProviderSession{ProviderSessionID: p.ThreadID, ProviderTurnID: p.TurnID}
	return usageObservation(p.Info, session, source, "usage_update", time.Now()), nil
}

// The callback captures only the shared writer authority. Attempt identity is
// carried separately so the broker can retain it on disk after dispatch ends.
func managedUsageRetention(observer seam.UsageObserver) (*managedbroker.UsageRetention, error) {
	if observer == nil {
		return nil, nil
	}
	source, ok := observer.(seam.NativeUsageRetentionObserver)
	if !ok {
		return nil, managedFailure("native_usage_retention_unsupported")
	}
	target, err := source.NativeUsageRetention()
	if err != nil || target.AttemptID == "" || target.Authority == nil || target.Authority.RetentionID() == "" {
		return nil, managedFailure("native_usage_retention_unavailable")
	}
	authority := target.Authority
	return &managedbroker.UsageRetention{AttemptID: target.AttemptID, AuthorityID: authority.RetentionID(),
		Observe: func(ctx context.Context, attempt seam.OpaqueID, event managedprocess.Event) error {
			observation, err := managedLateObservation(event)
			if err != nil {
				return err
			}
			return authority.ObserveRetainedNativeUsage(ctx, attempt, observation)
		}}, nil
}
