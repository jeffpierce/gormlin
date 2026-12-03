//go:build windows || darwin || linux

package cef

import "fmt"

// observedRefusal names one refusal of shim_ax_read.c's observed_read: the
// ReadError code, the cause the caller and the log carry, the CEF call that
// refused (if one did), and whether it means the DevTools bridge itself broke
// (ERROR) or only that the tab went away under the read (INFO).
type observedRefusal struct {
	code, cause, call string
	broken            bool
}

// Keyed by shim_ax_read.c's OBSERVED_* outcomes.
var observedRefusals = map[int]observedRefusal{
	1: {code: "closed", cause: "tab_not_live"},
	2: {code: "invalid_request", cause: "invalid_request", broken: true},
	3: {code: "unavailable", cause: "context_not_host_readable", broken: true},
	4: {code: "unavailable", cause: "browser_host_missing", call: "cef_browser_t.get_host", broken: true},
	5: {code: "unavailable", cause: "observer_registration_refused", call: "cef_browser_host_t.add_dev_tools_message_observer", broken: true},
	6: {code: "invalid_request", cause: "request_format_failed", call: "snprintf", broken: true},
	7: {code: "unavailable", cause: "devtools_submission_refused", call: "cef_browser_host_t.send_dev_tools_message", broken: true},
}

// observedReadRefused is the decision for a read the native shim refused
// before Chromium saw it. It logs which stage refused, which CEF call and what
// that call returned, and hands that cause to the caller with the code.
func (h *Host) observedReadRefused(id int32, handle Handle, kind string, outcome, returned int) *ReadError {
	refusal, known := observedRefusals[outcome]
	if !known {
		refusal = observedRefusal{code: "unavailable", cause: fmt.Sprintf("shim_outcome_%d", outcome), broken: true}
	}
	cause := refusal.cause
	if refusal.call != "" {
		cause = fmt.Sprintf("%s: %s returned %d", refusal.cause, refusal.call, returned)
	}
	attrs := []any{"module", moduleBrowser, "receipt", true, "request_id", id, "handle", handle,
		"read_kind", kind, "outcome", refusal.code, "shim_outcome", outcome, "cause", refusal.cause,
		"devtools_call", refusal.call, "call_returned", returned}
	if refusal.broken {
		h.log.Error("cef.ax.refused", attrs...)
	} else {
		h.log.Info("cef.ax.refused", attrs...)
	}
	return &ReadError{Code: refusal.code, Cause: cause}
}

// ReadCause says why the native shim refused the read before Chromium saw it
// ("" when it did not).
func (e *ReadError) ReadCause() string {
	if e == nil {
		return ""
	}
	return e.Cause
}
