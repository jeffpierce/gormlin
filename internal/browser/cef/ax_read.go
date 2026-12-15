//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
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
	"time"

	"github.com/jeffpierce/gormlin/internal/computeruse"
)

type AXReadMetadata struct {
	Source                string
	IgnoredNodesAvailable bool
	IgnoredNodesCause     string
	UnavailableRoles      map[string]string
}

type platformAXTarget struct {
	windowID         string
	geometryRevision uint64
}

type axPending struct {
	handle     Handle
	cancel     context.CancelFunc
	failedCode string
}

const maxAXReads = 64

type axHold struct {
	readers   int
	restoreID int32 // nonzero while one restore is queued for this handle
}

type axReadState struct {
	mu       sync.Mutex
	pending  map[int32]*axPending
	enabled  map[Handle]axHold
	restores chan Handle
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
	if len(state.pending) >= maxAXReads {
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
	if err := h.holdPlatformAccessibility(readCtx, id, handle); err != nil {
		return nil, id, AXReadMetadata{}, h.nativeAXRefused(id, handle, "accessibility_tree", "cef_accessibility_enable", err)
	}
	defer h.releasePlatformAccessibility(id, handle)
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
		} else if response.Cause == "stale_context" {
			code = "stale_context"
		}
		return nil, id, AXReadMetadata{}, h.nativeAXRefused(id, handle, "accessibility_tree", "platform_inspect",
			&ReadError{Code: code, Cause: cause})
	}
	if err := target.checkGeometry(readCtx, h, handle); err != nil {
		return nil, id, AXReadMetadata{}, h.nativeAXRefused(id, handle, "accessibility_tree", "platform_recheck", err)
	}
	if response.Truncated {
		return nil, id, AXReadMetadata{}, h.nativeAXRefused(id, handle, "accessibility_tree", "platform_tree_truncated",
			&ReadError{Code: "result_too_large", Cause: "native accessibility provider truncated the tree"})
	}
	platformNodeCount := len(response.Elements)
	documentRootCount := 0
	for _, element := range response.Elements {
		if element.Role == "document" {
			documentRootCount++
		}
	}
	response.Elements, err = selectPlatformAX(response, target)
	if err != nil {
		return nil, id, AXReadMetadata{}, h.nativeAXRefused(id, handle, "accessibility_tree", "browser_subtree_match", err)
	}
	rootID, rootRole := "", ""
	for _, element := range response.Elements {
		if element.Role == "document" && element.ParentID == "" {
			rootID, rootRole = element.ID, element.Role
			break
		}
	}
	h.log.Info("cef.ax.scope.selected", "module", moduleBrowser, "receipt", true,
		"request_id", id, "handle", handle, "source", nativeAXSource(),
		"root_id", rootID, "root_role", rootRole, "cause", "cef_document_subtree",
		"document_root_candidates", documentRootCount,
		"platform_node_count", platformNodeCount, "page_node_count", len(response.Elements),
		"excluded_node_count", platformNodeCount-len(response.Elements))
	roleSources := map[string]int{"aria_role": 0, "heading_level": 0, "landmark_type": 0, "localized_landmark_type": 0, "control_type": 0}
	for _, element := range response.Elements {
		roleSources[element.RoleSource]++
	}
	h.log.Info("cef.ax.roles.selected", "module", moduleBrowser, "receipt", true,
		"request_id", id, "cause", "aria_role_then_heading_then_landmark_then_control_type",
		"aria_role_count", roleSources["aria_role"], "heading_level_count", roleSources["heading_level"],
		"landmark_type_count", roleSources["landmark_type"],
		"localized_landmark_type_count", roleSources["localized_landmark_type"],
		"control_type_count", roleSources["control_type"])
	nodes, err := nativeAXNodes(response.Elements)
	if err != nil {
		return nil, id, AXReadMetadata{}, h.nativeAXRefused(id, handle, "accessibility_tree", "platform_tree_shape",
			&ReadError{Code: "result_type", Cause: err.Error()})
	}
	if derived := len(nodes) - len(response.Elements); derived > 0 {
		h.log.Info("cef.ax.names.derived", "module", moduleBrowser, "receipt", true,
			"request_id", id, "source", "uia_value_pattern", "cause", "control_value_exposed_as_accessible_text",
			"derived_node_count", derived)
	}
	stateCount := 0
	for _, node := range nodes {
		stateCount += len(node.Properties)
	}
	h.log.Info("cef.ax.states.mapped", "module", moduleBrowser, "receipt", true,
		"request_id", id, "source", nativeAXSource(), "cause", "platform_properties_to_accessibility_state_names",
		"node_count", len(nodes), "state_count", stateCount)
	raw, err := json.Marshal(struct {
		Nodes            []nativeAXNode    `json:"nodes"`
		UnavailableRoles map[string]string `json:"unavailable_roles,omitempty"`
	}{Nodes: nodes, UnavailableRoles: nativeAXUnavailableRoles(nativeAXSource())})
	if err != nil {
		return nil, id, AXReadMetadata{}, h.nativeAXRefused(id, handle, "accessibility_tree", "platform_tree_encode",
			&ReadError{Code: "result_type", Cause: err.Error()})
	}
	if failed := h.axFailedRead(id); failed != "" {
		return nil, id, AXReadMetadata{}, h.nativeAXRefused(id, handle, "accessibility_tree", "renderer_lifecycle",
			&ReadError{Code: failed, Cause: "renderer or browser lifecycle ended during native accessibility read"})
	}
	meta := AXReadMetadata{Source: nativeAXSource(), IgnoredNodesCause: "windowed_platform_tree"}
	meta.UnavailableRoles = nativeAXUnavailableRoles(meta.Source)
	h.log.Info("cef.ax.reply", "module", moduleBrowser, "receipt", true, "request_id", id,
		"handle", handle, "read_kind", "accessibility_tree", "success", true,
		"source", meta.Source, "ignored_nodes_available", false, "node_count", len(nodes),
		"unavailable_roles", meta.UnavailableRoles, "result_bytes", len(raw), "outcome", "observed")
	return raw, id, meta, nil
}

func nativeAXUnavailableRoles(source string) map[string]string {
	if source != "windows_uia" {
		return nil
	}
	return map[string]string{
		"InlineTextBox":                   "Chromium text-run nodes are absent from the UIA RawView; text is exposed as ControlType Text.",
		"MenuListPopup":                   "the collapsed select exposes a combobox Value pattern; its popup subtree is absent from UIA RawView.",
		"paragraph":                       "paragraphs are exposed as generic elements with text children; UIA provides no paragraph role or level.",
		"StaticText (button descendants)": "UIA folds button content into the button Name and exposes no descendant text node.",
	}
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
		return mapAXEnableOutcome(int(outcome))
	}
	return nil
}

func mapAXEnableOutcome(outcome int) error {
	switch outcome {
	case 1:
		return &ReadError{Code: "closed", Cause: "tab_not_live"}
	case 3:
		return &ReadError{Code: "unavailable", Cause: "context_not_host_readable"}
	default:
		return &ReadError{Code: "unavailable", Cause: fmt.Sprintf("CEF set_accessibility_state refused: outcome=%d", outcome)}
	}
}

func (h *Host) inspectPlatformAX(ctx context.Context, target platformAXTarget) (computeruse.Response, error) {
	started := time.Now()
	executable, err := os.Executable()
	if err != nil {
		return computeruse.Response{}, fmt.Errorf("current executable unavailable: %w", err)
	}
	dataRoot, err := os.MkdirTemp("", "gormlin-browser-ax-")
	if err != nil {
		return computeruse.Response{}, fmt.Errorf("private worker directory unavailable: %w", err)
	}
	backend := computeruse.NewWorkerBackend(executable, dataRoot, h.log)
	response, runErr := backend.Execute(ctx, computeruse.Request{Action: "inspect_stable", WindowID: target.windowID})
	closeErr := backend.Close()
	removeErr := os.RemoveAll(dataRoot)
	h.log.Info("cef.ax.worker.completed", "module", moduleBrowser, "receipt", true,
		"cause", "one_fresh_computer_use_helper_per_read", "worker_processes", 1,
		"tree_observations", response.InspectAttempts, "tree_wait_ms", response.InspectWaitMS,
		"tree_ready_cause", response.InspectReadyCause,
		"node_count", len(response.Elements), "elapsed_ms", time.Since(started).Milliseconds())
	if runErr != nil || closeErr != nil || removeErr != nil {
		return response, errors.Join(runErr, closeErr, removeErr)
	}
	return response, nil
}
