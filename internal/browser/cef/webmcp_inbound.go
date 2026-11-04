//go:build windows || darwin || linux

package cef

// webmcp_inbound.go -- C-to-Go exports of the WebMCP channel. All run on the
// CEF UI thread; the sink must not block. A panic in a sink is logged with its
// value and swallowed here, because a panic unwinding into C kills the process.

/*
#include "shim.h"
#include "shim_webmcp_go.h"
*/
import "C"

import (
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func webmcpContext(browserID C.int, frame *C.ushort, frameLen C.int, renderer *C.ushort,
	rendererLen C.int, context *C.ushort, contextLen C.int) seam.BrowserReadContext {
	return seam.BrowserReadContext{
		BrowserID:  int64(browserID),
		FrameID:    decodeUTF16(frame, frameLen),
		RendererID: decodeUTF16(renderer, rendererLen),
		ContextID:  decodeUTF16(context, contextLen),
	}
}

func webmcpGuard(what string, fn func()) {
	defer func() {
		if r := recover(); r != nil {
			webmcpLog().Error("webmcp.sink.panic", "module", webmcpModule, "callback", what,
				"panic", fmt.Sprint(r))
		}
	}()
	fn()
}

//export goCefWebMCPInbound
func goCefWebMCPInbound(handle C.int, browserID C.int, frame *C.ushort, frameLen C.int,
	renderer *C.ushort, rendererLen C.int, context *C.ushort, contextLen C.int,
	url *C.ushort, urlLen C.int, typ *C.ushort, typLen C.int, body *C.ushort, bodyLen C.int) {
	msg := seam.WebMCPPageMessage{
		Handle:     int32(handle),
		Context:    webmcpContext(browserID, frame, frameLen, renderer, rendererLen, context, contextLen),
		FrameURL:   decodeUTF16(url, urlLen),
		Type:       decodeUTF16(typ, typLen),
		Body:       decodeUTF16(body, bodyLen),
		ReceivedAt: time.Now(),
	}
	webmcpGuard("page_message", func() { currentWebMCPSink().PageMessage(msg) })
}

//export goCefWebMCPUndeliverable
func goCefWebMCPUndeliverable(handle C.int, browserID C.int, frame *C.ushort, frameLen C.int,
	renderer *C.ushort, rendererLen C.int, context *C.ushort, contextLen C.int,
	callID *C.ushort, callLen C.int, cause C.int) {
	target := webmcpContext(browserID, frame, frameLen, renderer, rendererLen, context, contextLen)
	reason := seam.WebMCPUndeliverableNotInstalled
	if cause == 1 {
		reason = seam.WebMCPUndeliverableStale
	}
	id := decodeUTF16(callID, callLen)
	webmcpGuard("undeliverable", func() {
		currentWebMCPSink().Undeliverable(int32(handle), target, id, reason)
	})
}

// webmcpContextReleased is called from goCefReadLifecycle phase 2.
func webmcpContextReleased(browserID C.int, frame *C.ushort, frameLen C.int,
	renderer *C.ushort, rendererLen C.int, context *C.ushort, contextLen C.int) {
	target := webmcpContext(browserID, frame, frameLen, renderer, rendererLen, context, contextLen)
	handle := int32(C.shim_webmcp_handle_for_browser(browserID))
	if handle == 0 {
		webmcpLog().Debug("webmcp.context.released_unmapped", "module", webmcpModule,
			"browser_id", target.BrowserID, "context_id", target.ContextID)
		return
	}
	webmcpGuard("context_released", func() { currentWebMCPSink().ContextReleased(handle, target) })
}

//export goCefWebMCPNative
func goCefWebMCPNative(handle C.int, browserID C.int, renderer *C.ushort, rendererLen C.int,
	context *C.ushort, contextLen C.int, event C.int, cause *C.ushort, causeLen C.int,
	detail *C.ushort, detailLen C.int) {
	why := webmcpSafeToken(decodeUTF16(cause, causeLen))
	text := decodeUTF16(detail, detailLen)
	attrs := []any{"module", webmcpModule, "handle", int32(handle), "browser_id", int64(browserID),
		"renderer_id", decodeUTF16(renderer, rendererLen), "context_id", decodeUTF16(context, contextLen)}
	log := webmcpLog()
	switch int(event) {
	case 1: // installed; detail is the URL scheme
		log.Debug("webmcp.native.install", append(attrs, "scheme", webmcpSafeToken(text))...)
	case 2: // skipped
		attrs = append(attrs, "cause", why, "scheme", webmcpSafeToken(text))
		switch why {
		case "scheme", "insecure_context":
			log.Debug("webmcp.native.install_skipped", attrs...)
		default:
			log.Warn("webmcp.native.install_skipped", attrs...)
		}
	case 3: // failed; detail is the script engine's message for our own script
		if why == "script_error" {
			attrs = append(attrs, "error", text)
		}
		log.Warn("webmcp.native.install_failed", append(attrs, "cause", why)...)
	case 4: // refused; detail is the page's type argument, sanitized
		log.Warn("webmcp.native.refused", append(attrs, "cause", why, "type", webmcpSafeToken(text))...)
	default:
		log.Warn("webmcp.native.unknown_event", append(attrs, "event", int(event))...)
	}
}

//export goCefWebMCPDropped
func goCefWebMCPDropped(browserID C.int, cause C.int, typ *C.ushort, typLen C.int) {
	names := map[int]string{
		1: "not_page_browser", 2: "not_main_frame", 3: "malformed", 4: "bad_type",
		5: "oversize", 6: "no_frame_identity", 7: "url_too_long",
	}
	name, ok := names[int(cause)]
	if !ok {
		name = rawCode("drop_cause", int(cause))
	}
	webmcpLog().Warn("webmcp.inbound.dropped", "effect", "page_message_ignored", "module", webmcpModule, "browser_id", int64(browserID),
		"cause", name, "type", webmcpSafeToken(decodeUTF16(typ, typLen)))
}
