//go:build windows || darwin || linux

package cef

/*
#include "shim_page_debug.h"
#include "shim_context_kind.h"
*/
import "C"

import "log/slog"

const pageLogPrivate = int(C.SHIM_CONTEXT_PRIVATE)

type pageLogOwner struct {
	handle Handle
	kind   int
}

func (o pageLogOwner) attrs(browserID int) []any {
	attrs := []any{"module", moduleBrowser, "handle", o.handle, "browser_id", browserID}
	switch o.kind {
	case C.SHIM_CONTEXT_CONTENT:
		return append(attrs, "untrusted", true)
	case pageLogPrivate:
		return append(attrs, "private", true, "detail_withheld", true)
	default:
		return append(attrs, "detail_withheld", true)
	}
}

func pageDebugEnabled(h *Host) bool {
	return h != nil && h.log != nil && inputTraceDebugEnabled(h.log)
}

//export goCefPageDebugLifetime
func goCefPageDebugLifetime(browserID, handle, kind C.int) {
	if h := getActiveHost(); h != nil {
		if handle == 0 {
			h.life.pageLogOwners.Delete(int(browserID))
		} else {
			h.life.pageLogOwners.Store(int(browserID), pageLogOwner{Handle(handle), int(kind)})
		}
	}
}

//export goCefPageDebugEnabled
func goCefPageDebugEnabled(browserID C.int) C.int {
	h := getActiveHost()
	if !pageDebugEnabled(h) {
		return 0
	}
	if browserID == 0 {
		return 1
	}
	if owner, ok := h.life.pageLogOwners.Load(int(browserID)); ok {
		return C.int(owner.(pageLogOwner).kind)
	}
	return 0
}

func pageDebugString(s *C.cef_string_t) string {
	if s == nil {
		return ""
	}
	if s.length > 64<<10 {
		return "[input withheld: exceeded 64 Ki UTF-16 units]"
	}
	return decodeUTF16((*C.ushort)(s.str), C.int(s.length))
}

//export goCefPageDebug
func goCefPageDebug(browserID, handle, kind C.int, detail *C.shim_page_detail_t,
	mainFrame C.int, tabURL, frameID, frameURL *C.cef_string_t) {
	h := getActiveHost()
	if !pageDebugEnabled(h) {
		return
	}
	owner := pageLogOwner{Handle(handle), int(kind)}
	if handle == 0 {
		projected, ok := h.life.pageLogOwners.Load(int(browserID))
		if !ok || projected.(pageLogOwner).kind != int(kind) {
			return
		}
		owner = projected.(pageLogOwner)
	}
	attrs := owner.attrs(int(browserID))
	public := owner.kind == C.SHIM_CONTEXT_CONTENT
	if mainFrame >= 0 {
		attrs = append(attrs, "main_frame", mainFrame != 0)
	}
	if public {
		attrs = append(attrs, "tab_url", pageLogURL(pageDebugString(tabURL)))
		if mainFrame >= 0 {
			attrs = append(attrs, "frame_id", pageLogBound(pageDebugString(frameID), pageLogTextLimit), "frame_url", pageLogURL(pageDebugString(frameURL)))
		}
	}

	code, status, flag := int(detail.code), int(detail.status), detail.flag > 0
	id := uint64(detail.id)
	target := func(key string) {
		if public {
			attrs = append(attrs, key, pageLogURL(pageDebugString(detail.url)))
		}
	}
	addText := func(key string) {
		if public {
			attrs = append(attrs, key, pageLogText(pageDebugString(detail.text)))
		}
	}
	msg := ""
	switch detail.kind {
	case C.PAGE_DEBUG_CONSOLE:
		msg = "cef.page_console.message"
		attrs = append(attrs, consoleMessageAttrs(public, code, status, pageDebugString(detail.text), pageDebugString(detail.source))...)
	case C.PAGE_DEBUG_LOAD_ERROR, C.PAGE_DEBUG_CERT_ERROR:
		msg = "cef.page_load.failed"
		attrs = append(attrs, "error_code", code)
		if detail.kind == C.PAGE_DEBUG_CERT_ERROR {
			msg = "cef.page_certificate.error"
			attrs = append(attrs, "error_text", C.GoString(detail.cause), "decision", "default_rejection")
		} else {
			addText("error_text")
		}
		target("failed_url")
	case C.PAGE_DEBUG_BEFORE_BROWSE, C.PAGE_DEBUG_LOAD_END, C.PAGE_DEBUG_REDIRECT, C.PAGE_DEBUG_ADDRESS:
		msg = "cef.page_navigation"
		phase := "before_browse"
		if detail.kind == C.PAGE_DEBUG_LOAD_END {
			phase = "load_end"
		} else if detail.kind == C.PAGE_DEBUG_ADDRESS {
			phase = "address_change"
		} else if detail.kind == C.PAGE_DEBUG_REDIRECT {
			phase = "redirect"
			attrs = append(attrs, "request_id", id)
			if public {
				attrs = append(attrs, "from_url", pageLogURL(pageDebugString(detail.source)))
			}
		}
		attrs = append(attrs, "phase", phase, "redirect", flag)
		if status > 0 {
			attrs = append(attrs, "http_status", status)
		}
		target("url")
	case C.PAGE_DEBUG_RESOURCE_FAILURE:
		msg = "cef.page_request.failed"
		attrs = append(attrs, "request_id", id, "status", resourceStatusName(status), "status_code", status)
		if status != int(C.UR_SUCCESS) || code != 0 {
			attrs = append(attrs, "error_code", code)
		}
		if detail.flag > 0 {
			attrs = append(attrs, "http_status", int(detail.flag))
		}
		target("url")
	case C.PAGE_DEBUG_POPUP:
		msg = "cef.page_popup.decision"
		attrs = append(attrs, popupDecisionAttrs(public, int64(id), code, int(detail.flag),
			C.GoString(detail.decision), C.GoString(detail.cause), pageDebugString(detail.url))...)
	case C.PAGE_DEBUG_DIALOG:
		msg = "cef.page_dialog"
		attrs = append(attrs, "dialog_id", id, "type", jsDialogKinds[code], "decision", C.GoString(detail.decision))
		if detail.cause != nil {
			attrs = append(attrs, "cause", C.GoString(detail.cause))
		}
		target("origin")
		addText("text")
		attrs = append(attrs, "reload", flag)
	case C.PAGE_DEBUG_RENDER_GONE:
		msg = "cef.page_renderer.terminated"
		attrs = append(attrs, "status", (RenderGoneInfo{Status: int64(status)}).StatusName(), "status_code", status, "error_code", code)
		addText("error_text")
	default:
		return
	}
	h.log.Debug(msg, attrs...)
}

func resourceStatusName(status int) string {
	switch status {
	case int(C.UR_SUCCESS):
		return "success"
	case int(C.UR_CANCELED):
		return "canceled"
	case int(C.UR_FAILED):
		return "failed"
	default:
		return rawCode("urlrequest_status", status)
	}
}

func consoleSeverityName(severity int) string {
	switch severity {
	case int(C.LOGSEVERITY_DEFAULT):
		return "default"
	case int(C.LOGSEVERITY_VERBOSE):
		return "verbose"
	case int(C.LOGSEVERITY_INFO):
		return "info"
	case int(C.LOGSEVERITY_WARNING):
		return "warning"
	case int(C.LOGSEVERITY_ERROR):
		return "error"
	case int(C.LOGSEVERITY_FATAL):
		return "fatal"
	case int(C.LOGSEVERITY_DISABLE):
		return "disabled"
	default:
		return rawCode("log_severity", severity)
	}
}

func consoleMessageAttrs(public bool, severity, line int, message, source string) []any {
	if !public {
		return []any{"console_level", consoleSeverityName(severity)}
	}
	return []any{"console_level", consoleSeverityName(severity), "text", pageLogText(message), "source", pageLogText(source), "line", line}
}

func popupDecisionAttrs(public bool, id int64, disposition, gesture int, decision, cause, url string) []any {
	attrs := []any{"popup_id", id, "decision", decision, "cause", cause}
	if disposition != 0 {
		attrs = append(attrs, "disposition", DispositionName(disposition))
	}
	if gesture >= 0 {
		attrs = append(attrs, "user_gesture", gesture != 0)
	}
	if public && url != "" {
		attrs = append(attrs, "target_url", pageLogURL(url))
	}
	return attrs
}

//export goCefPageDebugDialogOutcome
func goCefPageDebugDialogOutcome(browserID, handle C.int, id C.ulonglong, kind, accept, cause C.int) {
	h := getActiveHost()
	if !pageDebugEnabled(h) {
		return
	}
	owner := pageLogOwner{handle: Handle(handle)}
	if projected, ok := h.life.pageLogOwners.Load(int(browserID)); ok {
		owner = projected.(pageLogOwner)
	}
	if owner.handle == 0 {
		return
	}
	decision := "canceled"
	if cause == 0 {
		decision = "declined"
		if accept != 0 {
			decision = "accepted"
		}
	}
	if cause == 4 {
		decision = "declined"
	}
	reason := map[int]string{1: "cef_reset", 2: "cef_closed", 3: "browser_closed", 4: "quit_declined"}[int(cause)]
	h.log.Debug("cef.page_dialog", append(owner.attrs(int(browserID)),
		"dialog_id", uint64(id), "type", jsDialogKinds[int(kind)], "decision", decision, "cause", reason)...)
}

// LogPopupTabProjection records the application's decision after CEF supplied a native child.
func LogPopupTabProjection(log *slog.Logger, ev Event, decision, cause string) {
	if log == nil || !inputTraceDebugEnabled(log) {
		return
	}
	p := ev.Popup
	attrs := []any{"module", moduleBrowser, "handle", p.OpenerHandle,
		"popup_handle", ev.Handle, "popup_browser_id", p.BrowserID, "popup_id", p.PopupID,
		"disposition", DispositionName(p.Disposition), "decision", decision, "cause", cause}
	if p.Context == ContentContext && !p.PrivateOpener {
		attrs = append(attrs, "untrusted", true, "target_url", pageLogURL(p.URL))
	} else {
		attrs = append(attrs, "detail_withheld", true, "private", p.PrivateOpener || p.Context == PrivateContext)
	}
	log.Debug("cef.page_popup.decision", attrs...)
}
