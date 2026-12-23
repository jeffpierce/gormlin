//go:build windows || darwin || linux

package cef

/*
#include "shim_input_observe.h"
*/
import "C"

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// noteShownDocument keeps the main-frame document each tab shows, from the
// renderer's context messages. A released document leaves its frame without
// one until the next arrives.
func (h *Host) noteShownDocument(handle Handle, phase int, doc ReadContext) {
	if handle == 0 || !doc.Valid() {
		return
	}
	h.reads.mu.Lock()
	defer h.reads.mu.Unlock()
	if phase == 2 {
		if shown, ok := h.reads.shown[handle]; ok && shown != doc {
			return
		}
		doc = ReadContext{BrowserID: doc.BrowserID, FrameID: doc.FrameID}
	}
	if h.reads.shown == nil {
		h.reads.shown = make(map[Handle]ReadContext)
	}
	h.reads.shown[handle] = doc
}

// checkInputDocument runs on the CEF UI thread right before a key is sent. It
// asks the renderer nothing: a new document in the same frame is known from
// its context messages, one in another frame from the tab's main frame.
func (h *Host) checkInputDocument(ctx context.Context, handle Handle) error {
	expected, pinned := seam.BrowserInputContext(ctx)
	if !pinned {
		return nil
	}
	h.reads.mu.Lock()
	shown := h.reads.shown[handle]
	h.reads.mu.Unlock()
	if shown.FrameID == expected.FrameID && shown != expected {
		return &inputDeliveryError{code: "input_document_changed", cause: "renderer_document_changed"}
	}
	frame := utf16Units(expected.FrameID)
	if C.shim_input_observe_matches(C.int(handle), C.int(expected.BrowserID), u16ptr(frame), C.int(len(frame))) == 0 {
		return &inputDeliveryError{code: "input_document_changed", cause: "native_main_frame_changed"}
	}
	return nil
}
