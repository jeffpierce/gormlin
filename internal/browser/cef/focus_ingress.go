//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"sync"
	"time"
)

type focusIngressEvent struct {
	traceID string
	handle  int32
	context int32
	phase   int32
	focus   int32
	detail  int32
}

type focusIngressTrace struct {
	host   *Host
	log    *slog.Logger
	id     string
	events chan focusIngressEvent
	count  int
}

type focusIngressArmResult struct {
	state    int32
	hook     bool
	threadID uint64
}

var focusIngressMu sync.Mutex
var activeFocusIngress *focusIngressTrace

// ArmFocusIngressTrace observes native focus/key ingress for at most eight
// events or ten seconds. It never forwards or consumes input.
func (h *Host) ArmFocusIngressTrace(ctx context.Context, handle Handle, id string, logger *slog.Logger) (string, error) {
	if h == nil || len(id) == 0 || len(id) > 64 {
		return "", fmt.Errorf("cef: focus ingress trace identity")
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return "", err
		}
	}
	for _, c := range id {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '_' || c == '-') {
			return "", fmt.Errorf("cef: focus ingress trace identity")
		}
	}
	if logger == nil {
		logger = h.log
	}
	trace := &focusIngressTrace{host: h, log: logger, id: id, events: make(chan focusIngressEvent, 8)}
	focusIngressMu.Lock()
	if activeFocusIngress != nil {
		focusIngressMu.Unlock()
		return "", fmt.Errorf("cef: focus ingress trace already armed")
	}
	activeFocusIngress = trace
	focusIngressMu.Unlock()
	units := utf16Units(id)
	stateResult := make(chan focusIngressArmResult, 1)
	err := h.DoContext(ctx, func() error {
		state := int32(C.shim_focus_trace_arm(C.int(handle), u16ptr(units), C.int(len(units))))
		var nativeThread C.ulonglong
		nativeHook := C.shim_focus_getmessage_status(&nativeThread) != 0
		arm := focusIngressArmResult{state: state,
			hook:     nativeHook,
			threadID: uint64(nativeThread)}
		if state == -2 {
			trace.clearOwner()
		} else {
			// Once execution starts the native trace owns its cleanup, even if
			// the caller stops waiting before this tiny callback returns.
			go trace.run()
		}
		stateResult <- arm
		return nil
	})
	runtime.KeepAlive(units)
	if err != nil {
		var dispatch *DispatchError
		if !errors.As(err, &dispatch) || !dispatch.EffectStarted {
			trace.clearOwner()
		}
		return "", err
	}
	arm := <-stateResult
	if arm.state == -2 {
		return "", fmt.Errorf("cef: focus ingress trace unsupported or refused")
	}
	trace.log.Debug("cef focus ingress trace armed", "module", "shell",
		"trace_id", id, "native_getmessage_hook_installed", arm.hook,
		"native_getmessage_thread_id", arm.threadID)
	return focusStateName(arm.state), nil
}

func focusStateName(state int32) string {
	switch state {
	case 0:
		return "blurred"
	case 1:
		return "focused"
	default:
		return rawCode("focus_state", int(state))
	}
}

func (t *focusIngressTrace) run() {
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	for {
		select {
		case ev := <-t.events:
			t.log.Debug("cef focus ingress trace event", "module", "shell",
				"trace_id", ev.traceID, "source_handle", ev.handle,
				"context", contextKindName(ev.context), "phase", focusPhaseName(ev.phase),
				"logical_shell_view_focus", focusStateName(ev.focus),
				"focus_source", focusSourceName(ev.phase, ev.detail))
			t.count++
			if t.count >= 8 {
				t.finish("event_cap")
				return
			}
		case <-timer.C:
			t.finish("time_cap")
			return
		case <-t.host.doneCh:
			t.finish("host_closed")
			return
		}
	}
}

func (t *focusIngressTrace) finish(reason string) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = t.host.DoContext(ctx, func() error { C.shim_focus_trace_disarm(); return nil })
	t.clearOwner()
	t.log.Debug("cef focus ingress trace ended", "module", "shell",
		"trace_id", t.id, "events", t.count, "reason", reason)
}

func (t *focusIngressTrace) clearOwner() {
	focusIngressMu.Lock()
	if activeFocusIngress == t {
		activeFocusIngress = nil
	}
	focusIngressMu.Unlock()
}

func contextKindName(kind int32) string {
	switch kind {
	case 1:
		return "content"
	case 2:
		return "shell"
	case 5: // SHIM_CONTEXT_SECURE
		return "secure"
	default:
		return rawCode("context_kind", int(kind))
	}
}

func focusPhaseName(phase int32) string {
	switch phase {
	case 1:
		return "shell_view_focus"
	case 2:
		return "shell_view_blur"
	case 3:
		return "pre_renderer"
	case 4:
		return "post_renderer"
	case 5:
		return "window_fallback"
	case 6:
		return "browser_set_focus"
	case 7:
		return "browser_got_focus"
	case 8:
		return "shell_wm_lbuttondown"
	case 9:
		return "shell_native_mouse_entry"
	case 10:
		return "content_native_mouse_entry"
	default:
		return rawCode("focus_phase", int(phase))
	}
}

func focusSourceName(phase, detail int32) string {
	if phase != 6 {
		return "not_applicable"
	}
	switch detail {
	case 0:
		return "navigation"
	case 1:
		return "system"
	default:
		return rawCode("focus_source", int(detail))
	}
}

//export goCefFocusTrace
func goCefFocusTrace(handle C.int, contextKind C.int, phase C.int,
	focus C.int, detail C.int, id *C.ushort, idLength C.int) {
	if idLength <= 0 || idLength > 64 {
		return
	}
	traceID := decodeUTF16(id, idLength)
	focusIngressMu.Lock()
	trace := activeFocusIngress
	if trace != nil && trace.id == traceID {
		ev := focusIngressEvent{traceID: traceID, handle: int32(handle), context: int32(contextKind),
			phase: int32(phase), focus: int32(focus), detail: int32(detail)}
		select {
		case trace.events <- ev:
		default:
		}
	}
	focusIngressMu.Unlock()
}
