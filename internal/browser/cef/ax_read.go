//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"unsafe"
)

type axReply struct {
	value []byte
	err   error
}

type axPending struct {
	handle Handle
	done   chan axReply
	limit  int
	kind   string
}

type axReadState struct {
	mu      sync.Mutex
	pending map[int32]*axPending
}

var axSequence atomic.Int32

// observedReadByteLimit mirrors AX_RESULT_CAP in shim_ax_read.c.
const observedReadByteLimit = 48 * 1024 * 1024

func (h *Host) failObservedRendererReads(handle Handle, code string) {
	state := &h.axReads
	state.mu.Lock()
	defer state.mu.Unlock()
	for id, pending := range state.pending {
		if pending.handle != handle {
			continue
		}
		select {
		case pending.done <- axReply{err: &ReadError{Code: code}}:
			h.log.Info("cef.ax.reply", "module", moduleBrowser, "receipt", true,
				"request_id", id, "handle", handle, "read_kind", pending.kind, "outcome", code)
		default:
		}
	}
}

// ReadAXTree asks Chromium for its computed accessibility tree for the root
// document. The CEF observer copies only a bounded DevTools result; Go never
// waits on the CEF host thread for the renderer to answer.
func (h *Host) ReadAXTree(ctx context.Context, handle Handle) ([]byte, int32, error) {
	return h.observedRendererRead(ctx, handle, "accessibility_tree")
}

// The native shim owns all admitted method names and parameters.
func (h *Host) observedRendererRead(ctx context.Context, handle Handle, kind string) ([]byte, int32, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, 0, &ReadError{Code: readCodeForContext(err)}
	}
	if h == nil || handle <= 0 {
		return nil, 0, &ReadError{Code: "unavailable"}
	}
	if _, gone := h.RendererGone(handle); gone {
		return nil, 0, &ReadError{Code: RendererGoneCode}
	}
	id := axSequence.Add(1)
	if id <= 0 {
		return nil, 0, &ReadError{Code: "unavailable"}
	}
	state := &h.axReads
	state.mu.Lock()
	if state.pending == nil {
		state.pending = make(map[int32]*axPending)
	}
	if len(state.pending) >= 64 {
		state.mu.Unlock()
		return nil, id, &ReadError{Code: "busy"}
	}
	// Both kinds share the native observer cap (AX_RESULT_CAP). The tree's raw
	// CDP JSON runs ~350 bytes per node, so a real page is megabytes; the
	// 2,000-node bound is applied while parsing, not by refusing the bytes.
	limit := observedReadByteLimit
	pending := &axPending{handle: handle, done: make(chan axReply, 1), limit: limit, kind: kind}
	state.pending[id] = pending
	state.mu.Unlock()
	defer func() {
		state.mu.Lock()
		delete(state.pending, id)
		state.mu.Unlock()
	}()
	callCtx, cancel := readDeadline(ctx)
	defer cancel()
	h.log.Info("cef.ax.reserved", "module", moduleBrowser, "receipt", true,
		"request_id", id, "handle", handle, "read_kind", kind)
	// The dispatch runs the shim on the CEF UI thread; a shim refusal is
	// decided and logged after it returns (ax_refusal.go).
	var outcome, returned C.int
	err := h.DoContext(callCtx, func() error {
		switch kind {
		case "viewport_screenshot":
			outcome = C.shim_renderer_capture(C.int(handle), C.int(id), &returned)
		case "frame_tree":
			outcome = C.shim_frame_tree(C.int(handle), C.int(id), &returned)
		case "accessibility_tree":
			outcome = C.shim_ax_read(C.int(handle), C.int(id), &returned)
		default:
			return &ReadError{Code: "unavailable"}
		}
		return nil
	})
	if err == nil && outcome != 0 {
		return nil, id, h.observedReadRefused(id, handle, kind, int(outcome), int(returned))
	}
	if err != nil {
		var readErr *ReadError
		if errors.As(err, &readErr) {
			return nil, id, readErr
		}
		code := "unavailable"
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
		return nil, id, &ReadError{Code: code}
	}
	select {
	case reply := <-pending.done:
		if reply.err != nil {
			return nil, id, reply.err
		}
		return reply.value, id, nil
	case <-callCtx.Done():
		return nil, id, &ReadError{Code: readCodeForContext(callCtx.Err())}
	case <-h.stopCh:
		return nil, id, &ReadError{Code: "closed"}
	case <-h.doneCh:
		return nil, id, &ReadError{Code: "closed"}
	}
}

//export goCefAXResult
func goCefAXResult(handle C.int, messageID C.int, success C.int,
	result *C.char, resultLen C.int, tooLarge C.int) {
	h := getActiveHost()
	if h == nil {
		return
	}
	id := int32(messageID)
	state := &h.axReads
	state.mu.Lock()
	pending := state.pending[id]
	if pending == nil || pending.handle != Handle(handle) {
		state.mu.Unlock()
		// A late reply, or one for an id this host never reserved (another
		// observer's method on the same DevTools session).
		h.log.Debug("cef.ax.reply.dropped", "module", moduleBrowser, "request_id", id, "handle", int(handle),
			"success", success != 0, "raw_bytes", int(resultLen), "reason", "no_matching_pending_request")
		return
	}
	reply := axReply{}
	refusedBy := ""
	switch {
	case tooLarge != 0:
		refusedBy = "native_observer_cap"
		reply.err = &ReadError{Code: "result_too_large", ObservedBytes: int(resultLen), LimitBytes: observedReadByteLimit}
	case int(resultLen) > pending.limit:
		refusedBy = "host_read_limit"
		reply.err = &ReadError{Code: "result_too_large", ObservedBytes: int(resultLen), LimitBytes: pending.limit}
	case resultLen < 0 || result == nil:
		reply.err = &ReadError{Code: "result_type"}
	case success == 0:
		reply.err = &ReadError{Code: "evaluation_failed"}
	default:
		reply.value = C.GoBytes(unsafe.Pointer(result), resultLen)
	}
	code := "observed"
	if readErr, ok := reply.err.(*ReadError); ok {
		code = readErr.Code
	}
	attrs := []any{"module", moduleBrowser, "receipt", true,
		"request_id", id, "handle", handle, "read_kind", pending.kind, "success", reply.err == nil,
		"result_bytes", len(reply.value), "raw_bytes", int(resultLen), "limit_bytes", pending.limit, "outcome", code}
	if refusedBy != "" {
		h.log.Warn("cef.ax.reply", append(attrs, "refused_by", refusedBy)...)
	} else {
		h.log.Info("cef.ax.reply", attrs...)
	}
	select {
	case pending.done <- reply:
	default:
	}
	state.mu.Unlock()
}

//export goCefAXLifecycle
func goCefAXLifecycle(handle C.int, browserID C.int, phase C.int) {
	h := getActiveHost()
	if h == nil {
		return
	}
	name := "attached"
	if phase == 2 {
		name = "detached"
	}
	h.log.Info("cef.ax.agent", "module", moduleBrowser, "receipt", true,
		"handle", int(handle), "browser_id", int(browserID), "phase", name)
	if phase != 2 {
		return
	}
	h.failObservedRendererReads(Handle(handle), "agent_detached")
}
