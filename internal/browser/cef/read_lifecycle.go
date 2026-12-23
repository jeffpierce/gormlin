//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
int shim_table_find_by_browser_id(int browser_id);
*/
import "C"

//export goCefReadRejected
func goCefReadRejected(browserID C.int, request *C.ushort, requestLen C.int) {
	if h := getActiveHost(); h != nil {
		h.log.Info("cef.read.reply.rejected", "module", moduleBrowser, "receipt", true,
			"browser_id", int(browserID), "request_id", decodeUTF16(request, requestLen),
			"reason", "native_origin_mismatch_or_expired")
	}
}

//export goCefReadLifecycle
func goCefReadLifecycle(phase C.int, browserID C.int, frame *C.ushort, frameLen C.int,
	renderer *C.ushort, rendererLen C.int, contextID *C.ushort, contextLen C.int) {
	if h := getActiveHost(); h != nil {
		h.log.Info("cef.read.context_lifecycle", "module", moduleBrowser, "receipt", true,
			"phase", int(phase), "browser_id", int(browserID),
			"frame_id", decodeUTF16(frame, frameLen), "renderer_id", decodeUTF16(renderer, rendererLen),
			"context_id", decodeUTF16(contextID, contextLen))
		doc := ReadContext{BrowserID: int64(browserID),
			FrameID: decodeUTF16(frame, frameLen), RendererID: decodeUTF16(renderer, rendererLen),
			ContextID: decodeUTF16(contextID, contextLen)}
		h.noteInputDocument(int(phase), doc)
		h.noteShownDocument(Handle(C.shim_table_find_by_browser_id(browserID)), int(phase), doc)
		if phase == 2 {
			webmcpContextReleased(browserID, frame, frameLen, renderer, rendererLen, contextID, contextLen)
		}
	}
}
