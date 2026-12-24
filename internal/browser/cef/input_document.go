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

// shownDocument is the main-frame document a tab shows, as far as the last
// message from its renderer names it, and whether a main-frame navigation is
// under way. Every change to it and every key runs on the CEF UI thread.
type shownDocument struct {
	doc     ReadContext
	leaving bool
}

// show records a document its own renderer has just named. The caller holds mu.
func (s *readState) show(handle Handle, doc ReadContext) {
	if s.shown == nil {
		s.shown = make(map[Handle]shownDocument)
	}
	s.shown[handle] = shownDocument{doc: doc, leaving: s.shown[handle].leaving}
}

// noteShownDocument follows the renderer's context messages: 1 is a new
// document, 2 a released one.
func (h *Host) noteShownDocument(handle Handle, phase int, doc ReadContext) {
	if handle == 0 || !doc.Valid() {
		return
	}
	h.reads.mu.Lock()
	defer h.reads.mu.Unlock()
	if phase != 2 {
		h.reads.show(handle, doc)
	} else if h.reads.shown[handle].doc == doc {
		h.reads.show(handle, ReadContext{})
	}
}

// goCefMainNavigation hears of a main-frame navigation before its request is
// sent, so before there is a new document, and of its end: loading ended, or
// the navigation was aborted (a download, a 204, a cancelled one). pushState
// and a #fragment change are no such navigation.
//
//export goCefMainNavigation
func goCefMainNavigation(handle, started C.int) {
	if h := getActiveHost(); h != nil {
		h.noteMainNavigation(Handle(handle), started != 0)
	}
}

// noteMainNavigation forgets the document when a navigation starts, so typing
// measured in it stops even if the navigation brings nothing (a download, a
// 204). Once that has ended, the next measurement names the document again.
func (h *Host) noteMainNavigation(handle Handle, started bool) {
	if handle == 0 {
		return
	}
	h.reads.mu.Lock()
	defer h.reads.mu.Unlock()
	if started {
		h.reads.show(handle, ReadContext{})
	}
	if tab, ok := h.reads.shown[handle]; ok {
		tab.leaving = started
		h.reads.shown[handle] = tab
	}
}

// noteDocumentReplaced: the main frame committed a new document or an error
// page, or the tab closed. No document is known until a renderer names one.
func (h *Host) noteDocumentReplaced(handle Handle) {
	h.reads.mu.Lock()
	defer h.reads.mu.Unlock()
	delete(h.reads.shown, handle)
}

// checkInputDocument runs on the CEF UI thread right before a key is sent, and
// asks the renderer nothing. The measured document must still be the shown one
// with no navigation under way. The renderer named it when it was measured.
func (h *Host) checkInputDocument(ctx context.Context, handle Handle) error {
	expected, pinned := seam.BrowserInputContext(ctx)
	if !pinned {
		return nil
	}
	h.reads.mu.Lock()
	tab := h.reads.shown[handle]
	h.reads.mu.Unlock()
	if tab.leaving {
		return &inputDeliveryError{code: "input_document_changed", cause: "main_frame_navigation_started"}
	}
	if tab.doc != expected {
		return &inputDeliveryError{code: "input_document_changed", cause: "measured_document_not_shown"}
	}
	frame := utf16Units(expected.FrameID)
	if C.shim_input_observe_matches(C.int(handle), C.int(expected.BrowserID), u16ptr(frame), C.int(len(frame))) == 0 {
		return &inputDeliveryError{code: "input_document_changed", cause: "native_main_frame_changed"}
	}
	return nil
}
