package codex

import (
	"context"
	"errors"
	"time"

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
		if event.Request {
			return errors.New("managed late usage cannot be a request")
		}
		method, params, ok := NormalizeNotification(event.Method, event.Params)
		if !ok || method != notifyTokenUsage {
			return errors.New("managed late usage shape unqualified")
		}
		var p tokenUsageParams
		if err := decodeNotification(params, &p); err != nil {
			return errors.New("managed late usage decode failed")
		}
		if p.ThreadID == "" || p.TurnID == "" {
			return errors.New("managed late usage identity missing")
		}
		source := method
		if p.ObservedMethod != "" {
			source = p.ObservedMethod
		}
		session := &seam.ProviderSession{ProviderSessionID: p.ThreadID, ProviderTurnID: p.TurnID}
		// This event already passed exact broker ownership checks. A qualified
		// event may establish identity before the turn/start reply is delivered.
		if binding, ok := observer.(seam.NativeUsageTurnObserver); ok {
			if err := binding.ObserveNativeTurn(ctx, *session); err != nil {
				return err
			}
		}
		return late.ObserveLate(ctx, usageObservation(p.Info, session, source, "usage_update", time.Now()))
	}
}
