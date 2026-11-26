//go:build windows || darwin || linux

package cef

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/diag"
)

const inputHostUnavailable = "native_input_host_unavailable"

type nativeInputHostError struct {
	effectStarted bool
}

func (*nativeInputHostError) Error() string { return "cef: acquire_host returned NULL" }

func (*nativeInputHostError) InputRefusalCause() string { return "acquire_host_returned_null" }

func (e *nativeInputHostError) RefusalCode() string {
	if e.effectStarted {
		return ""
	}
	return inputHostUnavailable
}

func (h *Host) refuseInputHost(ctx context.Context, handle Handle, stage string, effectStarted bool) error {
	dispatch, _ := diag.DispatchFrom(ctx)
	outcome := "refused"
	if effectStarted {
		outcome = "effect_uncertain"
	}
	h.log.Warn("cef.input.refused", "module", moduleBrowser, "receipt", true,
		"dispatch_id", dispatch.ID, "handle", handle, "stage", stage, "outcome", outcome,
		"effect_started", effectStarted, "error_code", inputHostUnavailable, "cause", "acquire_host_returned_null")
	return &DispatchError{Code: inputHostUnavailable, EffectStarted: effectStarted, Cause: &nativeInputHostError{effectStarted: effectStarted}}
}
