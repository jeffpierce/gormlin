//go:build windows || darwin || linux

package cef

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
)

// sendUnobservedInput bounds the native send without claiming renderer
// delivery. Withdrawal and the send compete for the same claim, even when
// the UI thread has already entered dispatch preflight. A key is sent only
// while the tab shows the document its target was measured in.
func (h *Host) sendUnobservedInput(ctx context.Context, handle Handle, unit string,
	dispatch func(context.Context, func() error) error, send func() error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	started := time.Now()
	wait, cancel := context.WithTimeout(ctx, inputDeliveryTimeout)
	defer cancel()
	deadline, _ := wait.Deadline()
	var sentAt atomic.Pointer[time.Time]
	stopped := func(now time.Time) error {
		if !now.Before(deadline) {
			return context.DeadlineExceeded
		}
		return wait.Err()
	}
	err := dispatch(wait, func() error {
		now := time.Now()
		if err := stopped(now); err != nil {
			return stoppedInputDispatch(&sentAt, err)
		}
		if unit == "key" {
			if err := h.checkInputDocument(ctx, handle); err != nil {
				return err
			}
		}
		if !sentAt.CompareAndSwap(nil, &now) {
			return stoppedInputDispatch(&sentAt, stopped(time.Now()))
		}
		err := send()
		if cause := stopped(time.Now()); cause != nil {
			return stoppedInputDispatch(&sentAt, cause)
		}
		return err
	})
	if err == nil {
		return nil
	}
	var delivery *inputDeliveryError
	var refusal interface{ RefusalCode() string }
	var native *DispatchError
	switch {
	case errors.As(err, &delivery):
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		err = stoppedInputDispatch(&sentAt, err)
	case errors.As(err, &refusal):
		// Retain the platform-specific wheel and missing-host causes.
	case errors.As(err, &native) && native.EffectStarted && sentAt.Load() != nil:
		err = stoppedInputDispatch(&sentAt, native)
	default:
		err = nativeInputGuardRefusal(err)
	}
	if errors.As(err, &delivery) {
		trace, _ := diag.DispatchFrom(ctx)
		outcome := "refused"
		if delivery.effectStarted {
			outcome = "delivery_unconfirmed"
		}
		h.log.Info("cef.input.send_interrupted", "module", moduleBrowser, "receipt", true,
			"dispatch_id", trace.ID, "handle", handle, "native_unit", unit,
			"outcome", outcome, "cause", delivery.cause, "error_code", delivery.code,
			"effect_started", delivery.effectStarted, "elapsed_ms", time.Since(started).Milliseconds())
	}
	return err
}
