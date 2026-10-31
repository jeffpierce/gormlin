//go:build windows || darwin || linux

package cef

// webmcp.go -- the Go side of the WebMCP native channel: the sink the host
// service registers, the polyfill hand-off to C, and the host-to-page post.
// The wire is internal/seam/webmcp_page.go. Inbound traffic arrives through
// the exports in webmcp_inbound.go on the CEF UI thread.

/*
#include "shim.h"
#include "shim_webmcp_go.h"
*/
import "C"

import (
	"context"
	"errors"
	"runtime"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/webmcpjs"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const webmcpPostDeadline = 5 * time.Second

type webmcpSinkBox struct{ sink seam.WebMCPPageSink }

var webmcpSink atomic.Pointer[webmcpSinkBox]

// init hands the polyfill to C once. Every page browser created afterwards
// carries it in extra_info; creation fails with an exact cause if this did not
// happen, so a failure here is a build defect (an empty or oversize script),
// not a runtime condition.
func init() {
	script := utf16Units(webmcpjs.Script())
	ok := C.shim_webmcp_set_script(u16ptr(script), C.int(len(script)))
	runtime.KeepAlive(script)
	if ok == 0 {
		panic("cef: the WebMCP polyfill was refused by the native channel (empty or over 1 MiB)")
	}
}

// SetWebMCPSink registers the receiver of page messages, undeliverable answers
// and context releases. A nil sink restores the default, which logs and drops.
// Sink methods run on the CEF UI thread and must not block.
func (h *Host) SetWebMCPSink(sink seam.WebMCPPageSink) {
	if sink == nil {
		webmcpSink.Store(nil)
	} else {
		webmcpSink.Store(&webmcpSinkBox{sink: sink})
	}
	if h != nil {
		h.log.Info("webmcp.sink.set", "module", string(seam.ModuleBrowserWebMCP), "receipt", true,
			"custom", sink != nil)
	}
}

func currentWebMCPSink() seam.WebMCPPageSink {
	if box := webmcpSink.Load(); box != nil {
		return box.sink
	}
	return logOnlyWebMCPSink{}
}

// WebMCPPost sends one host body to the polyfill of exactly target in the
// handle's main frame. It runs through DoContext with a 5 s deadline (less if
// ctx ends first) and fails only with *seam.WebMCPPostError. A target that went
// stale on the way is not an error here: it arrives through Sink.Undeliverable.
func (h *Host) WebMCPPost(ctx context.Context, handle Handle, target seam.BrowserReadContext,
	callID, body string) error {
	fail := func(code string) error {
		return &seam.WebMCPPostError{Code: code, Handle: int32(handle), CallID: callID}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if h == nil || handle <= 0 {
		return fail(seam.WebMCPPostUnavailable)
	}
	callUnits, bodyUnits := utf16Units(callID), utf16Units(body)
	if !target.Valid() || len(callUnits) == 0 || len(callUnits) > seam.WebMCPMaxCallIDUnits ||
		len(bodyUnits) == 0 {
		return fail(seam.WebMCPPostInvalidRequest)
	}
	if len(bodyUnits) > seam.WebMCPMaxHostBodyUnits {
		return fail(seam.WebMCPPostBodyTooLarge)
	}
	if err := ctx.Err(); err != nil {
		return fail(seam.WebMCPPostTimeout)
	}
	if _, fenced := h.RendererGone(handle); fenced {
		return fail(seam.WebMCPPostRendererGone)
	}
	callCtx, cancel := readDeadline(ctx)
	defer cancel()
	renderer, contextID := utf16Units(target.RendererID), utf16Units(target.ContextID)
	started := time.Now()
	err := h.DoContext(callCtx, func() error {
		rc := int(C.shim_webmcp_post(C.int(handle), C.int(target.BrowserID),
			u16ptr(renderer), C.int(len(renderer)), u16ptr(contextID), C.int(len(contextID)),
			u16ptr(callUnits), C.int(len(callUnits)), u16ptr(bodyUnits), C.int(len(bodyUnits))))
		runtime.KeepAlive(renderer)
		runtime.KeepAlive(contextID)
		runtime.KeepAlive(callUnits)
		runtime.KeepAlive(bodyUnits)
		switch rc {
		case 0:
			return nil
		case 2:
			// The handle's browser is not the one the target names.
			currentWebMCPSink().Undeliverable(int32(handle), target, callID,
				seam.WebMCPUndeliverableStale)
			return nil
		case 3:
			return fail(seam.WebMCPPostInvalidRequest)
		default:
			return fail(seam.WebMCPPostUnavailable)
		}
	})
	code := ""
	var postErr *seam.WebMCPPostError
	switch {
	case err == nil:
	case errors.As(err, &postErr):
		code = postErr.Code
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		code = seam.WebMCPPostTimeout
	case errors.Is(err, ErrHostClosed):
		code = seam.WebMCPPostClosed
	case errors.Is(err, ErrHostBusy):
		code = seam.WebMCPPostBusy
	default:
		var dispatch *DispatchError
		if errors.As(err, &dispatch) && dispatch.Code == RendererGoneCode {
			code = seam.WebMCPPostRendererGone
		} else {
			code = seam.WebMCPPostUnavailable
		}
	}
	h.log.Debug("webmcp.post", "module", string(seam.ModuleBrowserWebMCP), "handle", int32(handle),
		"call_id", callID, "context_id", target.ContextID, "body_units", len(bodyUnits),
		"post_ms", time.Since(started).Milliseconds(), "refused", code)
	if code != "" {
		return fail(code)
	}
	return nil
}
