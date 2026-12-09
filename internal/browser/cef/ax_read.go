//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
extern int shim_ax_enable_accessibility(int handle);
*/
import "C"

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"

	"github.com/jeffpierce/gormlin/internal/computeruse"
)

type AXReadMetadata struct {
	Source                string
	IgnoredNodesAvailable bool
	IgnoredNodesCause     string
}

type platformAXTarget struct {
	windowID string
	childX   int
	childY   int
	width    int
	height   int
}

type axPending struct {
	handle     Handle
	cancel     context.CancelFunc
	failedCode string
}

type axReadState struct {
	mu      sync.Mutex
	pending map[int32]*axPending
}

var axSequence atomic.Int32

// ReadAXTree reads the exact browser's platform accessibility subtree. CEF
// exposes the native tree when accessibility is enabled for a windowed view;
// Chromium's renderer API does not provide ignored state or reasons.
func (h *Host) ReadAXTree(ctx context.Context, handle Handle) ([]byte, int32, AXReadMetadata, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, 0, AXReadMetadata{}, &ReadError{Code: readCodeForContext(err), Cause: err.Error()}
	}
	if h == nil || handle <= 0 {
		return nil, 0, AXReadMetadata{}, &ReadError{Code: "unavailable", Cause: "invalid CEF browser handle"}
	}
	if _, gone := h.RendererGone(handle); gone {
		return nil, 0, AXReadMetadata{}, &ReadError{Code: RendererGoneCode, Cause: "CEF renderer has exited"}
	}
	id := axSequence.Add(1)
	if id <= 0 {
		return nil, id, AXReadMetadata{}, &ReadError{Code: "unavailable", Cause: "accessibility request id exhausted"}
	}
	callCtx, deadlineCancel := readDeadline(ctx)
	defer deadlineCancel()
	readCtx, cancel := context.WithCancel(callCtx)
	defer cancel()
	state := &h.axReads
	state.mu.Lock()
	if len(state.pending) >= 64 {
		state.mu.Unlock()
		return nil, id, AXReadMetadata{}, &ReadError{Code: "busy", Cause: "native accessibility read limit reached"}
	}
	if state.pending == nil {
		state.pending = make(map[int32]*axPending)
	}
	state.pending[id] = &axPending{handle: handle, cancel: cancel}
	state.mu.Unlock()
	defer func() {
		state.mu.Lock()
		delete(state.pending, id)
		state.mu.Unlock()
	}()
	go func() {
		select {
		case <-h.stopCh:
			h.failObservedRendererReads(handle, "closed")
		case <-h.doneCh:
			h.failObservedRendererReads(handle, "closed")
		case <-readCtx.Done():
		}
	}()
	h.log.Info("cef.ax.reserved", "module", moduleBrowser, "receipt", true,
		"request_id", id, "handle", handle, "read_kind", "accessibility_tree", "route", "platform_accessibility")
	if err := h.enablePlatformAccessibility(readCtx, handle); err != nil {
		return nil, id, AXReadMetadata{}, h.nativeAXRefused(id, handle, "accessibility_tree", "cef_accessibility_enable", err)
	}
	target, err := nativeAXTarget(readCtx, h, handle)
	if err != nil {
		return nil, id, AXReadMetadata{}, h.nativeAXRefused(id, handle, "accessibility_tree", "platform_target", err)
	}
	response, err := h.inspectPlatformAX(readCtx, target)
	if err != nil {
		return nil, id, AXReadMetadata{}, h.nativeAXRefused(id, handle, "accessibility_tree", "platform_inspect", err)
	}
	if !response.OK {
		cause := response.Cause
		if response.Message != "" {
			cause += ": " + response.Message
		}
		code := "unavailable"
		if response.Cause == "window_stale_or_invalid" {
			code = "closed"
		}
		return nil, id, AXReadMetadata{}, h.nativeAXRefused(id, handle, "accessibility_tree", "platform_inspect",
			&ReadError{Code: code, Cause: cause})
	}
	if response.Truncated {
		return nil, id, AXReadMetadata{}, h.nativeAXRefused(id, handle, "accessibility_tree", "platform_tree_truncated",
			&ReadError{Code: "result_too_large", Cause: "native accessibility provider truncated the tree"})
	}
	response.Elements, err = selectPlatformAX(response, target)
	if err != nil {
		return nil, id, AXReadMetadata{}, h.nativeAXRefused(id, handle, "accessibility_tree", "browser_subtree_match", err)
	}
	nodes, err := nativeAXNodes(response.Elements)
	if err != nil {
		return nil, id, AXReadMetadata{}, h.nativeAXRefused(id, handle, "accessibility_tree", "platform_tree_shape",
			&ReadError{Code: "result_type", Cause: err.Error()})
	}
	raw, err := json.Marshal(struct {
		Nodes []nativeAXNode `json:"nodes"`
	}{Nodes: nodes})
	if err != nil {
		return nil, id, AXReadMetadata{}, h.nativeAXRefused(id, handle, "accessibility_tree", "platform_tree_encode",
			&ReadError{Code: "result_type", Cause: err.Error()})
	}
	if failed := h.axFailedRead(id); failed != "" {
		return nil, id, AXReadMetadata{}, h.nativeAXRefused(id, handle, "accessibility_tree", "renderer_lifecycle",
			&ReadError{Code: failed, Cause: "renderer or browser lifecycle ended during native accessibility read"})
	}
	meta := AXReadMetadata{Source: nativeAXSource(), IgnoredNodesCause: "windowed_platform_tree"}
	h.log.Info("cef.ax.reply", "module", moduleBrowser, "receipt", true, "request_id", id,
		"handle", handle, "read_kind", "accessibility_tree", "success", true,
		"source", meta.Source, "ignored_nodes_available", false, "node_count", len(nodes),
		"result_bytes", len(raw), "outcome", "observed")
	return raw, id, meta, nil
}

func (h *Host) axFailedRead(id int32) string {
	state := &h.axReads
	state.mu.Lock()
	defer state.mu.Unlock()
	if pending := state.pending[id]; pending != nil {
		return pending.failedCode
	}
	return ""
}

func (h *Host) failObservedRendererReads(handle Handle, code string) {
	state := &h.axReads
	state.mu.Lock()
	defer state.mu.Unlock()
	for id, pending := range state.pending {
		if pending.handle != handle {
			continue
		}
		pending.failedCode = code
		pending.cancel()
		h.log.Info("cef.ax.reply", "module", moduleBrowser, "receipt", true,
			"request_id", id, "handle", handle, "read_kind", "accessibility_tree",
			"success", false, "outcome", code, "cause", "renderer_or_browser_lifecycle")
	}
}

func (h *Host) enablePlatformAccessibility(ctx context.Context, handle Handle) error {
	var outcome C.int
	err := h.DoContext(ctx, func() error {
		outcome = C.shim_ax_enable_accessibility(C.int(handle))
		return nil
	})
	if err != nil {
		return err
	}
	if outcome != 0 {
		if outcome == 1 {
			return &ReadError{Code: "closed", Cause: "CEF browser is gone or is not a readable page"}
		}
		return &ReadError{Code: "unavailable", Cause: fmt.Sprintf("CEF set_accessibility_state refused: outcome=%d", int(outcome))}
	}
	return nil
}

func (h *Host) inspectPlatformAX(ctx context.Context, target platformAXTarget) (computeruse.Response, error) {
	executable, err := os.Executable()
	if err != nil {
		return computeruse.Response{}, fmt.Errorf("current executable unavailable: %w", err)
	}
	dataRoot, err := os.MkdirTemp("", "gormlin-browser-ax-")
	if err != nil {
		return computeruse.Response{}, fmt.Errorf("private worker directory unavailable: %w", err)
	}
	backend := computeruse.NewWorkerBackend(executable, dataRoot, h.log)
	response, runErr := backend.Execute(ctx, computeruse.Request{Action: "inspect", WindowID: target.windowID})
	closeErr := backend.Close()
	removeErr := os.RemoveAll(dataRoot)
	if runErr != nil || closeErr != nil || removeErr != nil {
		return response, errors.Join(runErr, closeErr, removeErr)
	}
	return response, nil
}
