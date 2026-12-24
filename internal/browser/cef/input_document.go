//go:build windows || darwin || linux

package cef

/*
#include "shim_input_observe.h"
*/
import "C"

import (
	"context"
	"slices"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// shownDocument is the main-frame document a tab shows, as far as the last
// message from its renderer names it, and the addresses of the main-frame
// navigations under way, oldest first. Every change to it and every key runs
// on the CEF UI thread.
type shownDocument struct {
	doc     ReadContext
	leaving []string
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

// goCefMainNavigationStarted hears of a main-frame navigation before its
// request is sent, so before there is a new document, and of its redirects.
// pushState and a #fragment change are no such navigation.
//
//export goCefMainNavigationStarted
func goCefMainNavigationStarted(handle, redirect C.int, url *C.ushort, urlLen C.int) {
	if h := getActiveHost(); h != nil {
		h.noteNavigationStarted(Handle(handle), decodeUTF16(url, urlLen), redirect != 0)
	}
}

// goCefMainNavigationAborted: a navigation ended without a document (a
// download, a 204, a cancelled or superseded one).
//
//export goCefMainNavigationAborted
func goCefMainNavigationAborted(handle C.int, url *C.ushort, urlLen C.int) {
	if h := getActiveHost(); h != nil {
		h.noteNavigationAborted(Handle(handle), decodeUTF16(url, urlLen))
	}
}

//export goCefMainLoadingEnded
func goCefMainLoadingEnded(handle C.int) {
	if h := getActiveHost(); h != nil {
		h.noteLoadingEnded(Handle(handle))
	}
}

// noteNavigationStarted forgets the document, so typing measured in it stops
// even if the navigation brings nothing (a download, a 204). Once that has
// ended, the next measurement names the document again. Only the newest
// navigation can still be redirected; it goes on under its new address.
func (h *Host) noteNavigationStarted(handle Handle, url string, redirect bool) {
	if handle == 0 {
		return
	}
	h.reads.mu.Lock()
	defer h.reads.mu.Unlock()
	h.reads.show(handle, ReadContext{})
	tab := h.reads.shown[handle]
	if last := len(tab.leaving) - 1; redirect && last >= 0 {
		tab.leaving[last] = url
	} else {
		tab.leaving = append(tab.leaving, url)
	}
	h.reads.shown[handle] = tab
}

// noteNavigationAborted ends one navigation to url, the address CEF gives both
// when it starts and when it fails. Any other one keeps typing stopped, also
// a second one to the same address.
func (h *Host) noteNavigationAborted(handle Handle, url string) {
	h.reads.mu.Lock()
	defer h.reads.mu.Unlock()
	tab := h.reads.shown[handle]
	if i := slices.Index(tab.leaving, url); i >= 0 {
		tab.leaving = slices.Delete(tab.leaving, i, i+1)
		h.reads.shown[handle] = tab
	}
}

// noteLoadingEnded: the tab is idle, so no navigation is under way.
func (h *Host) noteLoadingEnded(handle Handle) {
	h.reads.mu.Lock()
	defer h.reads.mu.Unlock()
	if tab, ok := h.reads.shown[handle]; ok {
		tab.leaving = nil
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
	if len(tab.leaving) > 0 {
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
