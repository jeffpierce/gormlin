//go:build windows || darwin || linux

package cef

import (
	"context"
	"errors"
)

func (h *Host) nativeAXRefused(id int32, handle Handle, kind, stage string, err error) *ReadError {
	code := "unavailable"
	cause := stage
	var nativeReadErr *ReadError
	if errors.As(err, &nativeReadErr) {
		code = nativeReadErr.Code
		if nativeReadErr.Cause != "" {
			cause = nativeReadErr.Cause
		}
	} else if err != nil {
		cause += ": " + err.Error()
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		code = "timeout"
	case errors.Is(err, context.Canceled):
		code = "cancelled"
	case errors.Is(err, ErrHostBusy):
		code = "busy"
	case errors.Is(err, ErrHostClosed):
		code = "closed"
	}
	state := &h.axReads
	state.mu.Lock()
	if pending := state.pending[id]; pending != nil && pending.failedCode != "" {
		code = pending.failedCode
		cause += ": interrupted by " + pending.failedCode
	}
	state.mu.Unlock()
	h.log.Warn("cef.ax.refused", "module", moduleBrowser, "receipt", true, "request_id", id,
		"handle", handle, "read_kind", kind, "outcome", code, "route", "platform_accessibility",
		"stage", stage, "cause", cause)
	return &ReadError{Code: code, Cause: cause}
}

// ReadCause returns the native route stage and cause when a platform read is refused.
func (e *ReadError) ReadCause() string {
	if e == nil {
		return ""
	}
	return e.Cause
}
