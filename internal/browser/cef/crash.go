//go:build windows || darwin || linux

package cef

// crash.go -- renderer-process termination: what the host records when a
// page's renderer dies, what it refuses while it is dead, and what it cleans
// up. The C side (shim_handlers.c on_render_process_terminated) only reports;
// every decision below is made here.
//
// WHY A REFUSAL AND NOT A RETRY: a dead renderer swallows host-injected input
// and renderer-owned reads without failing. Before this, a click into a
// crashed page returned nil and a read waited out its 5s deadline and reported
// "timeout" -- an invented state, not the observed cause. The handle itself
// stays valid (CEF keeps the browser object; a reload respawns the renderer),
// so the refusal is scoped to the commands that need a live renderer and
// navigation/reload/close stay open as the recovery and cleanup route.
//
// CONTRACT: the browser host's rejection taxonomy is declared additive
// ("extensions are additive"); renderer_gone is such an extension. The CEF
// host has no crash clause yet -- requested as an amendment, because CEF's
// ProcessFailed equivalent replaces WebView2's signal and the existing
// vocabulary does not cover it.

import (
	"errors"
	"strconv"
	"strings"
)

// ErrRendererGone is the cause carried by every renderer_gone refusal, so
// callers can errors.Is it without depending on the code string.
var ErrRendererGone = errors.New("cef: renderer process terminated")

// RendererGoneCode is the DispatchError/ReadError code for a command refused
// because the target's renderer process is gone.
const RendererGoneCode = "renderer_gone"

// RenderGoneInfo is the decoded SHIM_EV_RENDERGONE payload: aux carries
// cef_termination_status_t, str carries "<error_code>|<error_string>".
type RenderGoneInfo struct {
	Status int64
	Code   int64
	Text   string
}

// StatusName maps cef_termination_status_t to CEF's own enumerator name, so a
// receipt reads as the engine's cause rather than a bare integer. Unknown
// values carry the raw integer rather than being guessed at.
func (i RenderGoneInfo) StatusName() string {
	switch i.Status {
	case 0:
		return "abnormal_termination"
	case 1:
		return "process_was_killed"
	case 2:
		return "process_crashed"
	case 3:
		return "out_of_memory"
	case 4:
		return "launch_failed"
	case 5:
		return "integrity_failure"
	default:
		return rawCode("termination_status", int(i.Status))
	}
}

// decodeRenderGone splits the shim's '|'-joined payload. A malformed payload
// degrades to an unparsed text field; it never panics on engine input (same
// rule decodeEvent's console branch follows).
func decodeRenderGone(str string, aux int64) RenderGoneInfo {
	info := RenderGoneInfo{Status: aux}
	head, tail, found := strings.Cut(str, "|")
	if !found {
		info.Text = str
		return info
	}
	info.Text = tail
	if code, err := strconv.ParseInt(head, 10, 64); err == nil {
		info.Code = code
	} else {
		// Keep the unparsed prefix rather than dropping it: a changed shim
		// wire should be visible in the receipt, not silently zeroed.
		info.Text = str
	}
	return info
}

// markRendererGone records the termination, emits the operator receipt (Warn,
// so it is available with no --debug selection), and fails every
// renderer-owned read still waiting on that handle. Called from dispatchEvent,
// which may run on any CEF-internal thread.
func (h *Host) markRendererGone(handle Handle, info RenderGoneInfo) {
	if h == nil {
		return
	}
	if handle <= 0 {
		// The browser already left the slot table (a crash racing close).
		// Reported, but there is no live handle to fence.
		h.log.Warn("cef.renderer.terminated", append([]any{"module", moduleBrowser, "receipt", true,
			"handle", int32(handle), "status", info.StatusName(), "status_code", info.Status,
			"error_code", info.Code}, append(HelperExitAttrs(info.Code),
			"error_text", info.Text, "fenced", false)...)...)
		return
	}
	h.mu.Lock()
	if h.rendererGone == nil {
		h.rendererGone = make(map[Handle]RenderGoneInfo)
	}
	h.rendererGone[handle] = info
	_, live := h.handles[handle]
	h.mu.Unlock()
	h.log.Warn("cef.renderer.terminated", append([]any{"module", moduleBrowser, "receipt", true,
		"handle", int32(handle), "status", info.StatusName(), "status_code", info.Status,
		"error_code", info.Code}, append(HelperExitAttrs(info.Code),
		"error_text", info.Text, "fenced", true, "handle_live", live)...)...)
	h.failReadsForHandle(handle)
	h.failObservedRendererReads(handle, RendererGoneCode)
}

// clearRendererGone drops the fence. Called on CREATED and on the next
// main-frame load start for the handle: a renderer that has begun loading
// again is an observed recovery, not an assumed one.
func (h *Host) clearRendererGone(handle Handle) {
	if h == nil || handle <= 0 {
		return
	}
	h.mu.Lock()
	info, fenced := h.rendererGone[handle]
	delete(h.rendererGone, handle)
	h.mu.Unlock()
	if fenced {
		h.log.Info("cef.renderer.recovered", "module", moduleBrowser, "receipt", true,
			"handle", int32(handle), "previous_status", info.StatusName())
	}
}

// RendererGone reports whether handle's renderer is currently fenced, and the
// termination that fenced it. Diagnostic read: host-owned state, no round trip
// onto the host thread (admission A3).
func (h *Host) RendererGone(handle Handle) (RenderGoneInfo, bool) {
	if h == nil {
		return RenderGoneInfo{}, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	info, fenced := h.rendererGone[handle]
	return info, fenced
}

// refuseRendererGone is the admission gate for any command that needs a live
// renderer. It returns a typed DispatchError with EffectStarted false -- the
// refusal happens before anything is queued, so the caller can say the effect
// never began (C1/C5 honesty), and nil when the renderer is live.
func (h *Host) refuseRendererGone(handle Handle, operation string) error {
	info, fenced := h.RendererGone(handle)
	if !fenced {
		return nil
	}
	h.log.Info("cef.renderer.refused", "module", moduleBrowser, "receipt", true,
		"handle", int32(handle), "operation", operation, "outcome", RendererGoneCode,
		"effect_started", false, "status", info.StatusName(), "error_code", info.Code)
	return &DispatchError{Code: RendererGoneCode, Cause: ErrRendererGone}
}

// failReadsForHandle settles every pending renderer-owned read for handle with
// the real cause instead of letting it expire as a timeout. The waiter still
// removes its own map entry (finishRead), so this only publishes the reply.
func (h *Host) failReadsForHandle(handle Handle) {
	state := stateForRead(h)
	if state == nil {
		return
	}
	failed := make([]string, 0, 4)
	state.mu.Lock()
	for op, p := range state.pending {
		if p == nil || p.handle != handle {
			continue
		}
		select {
		case p.done <- readReply{err: &ReadError{Code: RendererGoneCode, RequestID: op}}:
			failed = append(failed, op)
		default:
		}
	}
	state.mu.Unlock()
	for _, op := range failed {
		h.log.Info("cef.read.renderer_gone", "module", moduleBrowser, "receipt", true,
			"request_id", op, "handle", int32(handle), "outcome", RendererGoneCode)
	}
}
