package main

import (
	"fmt"

	"github.com/jeffpierce/gormlin/internal/bridge"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type clipboardRequestPayload struct {
	RequestID string `json:"request_id"`
	Action    string `json:"action"`
	Src       string `json:"src,omitempty"`
	Text      string `json:"text,omitempty"`
}

type clipboardOutcomePayload struct {
	Action  string `json:"action"`
	Outcome string `json:"outcome"`
	Cause   string `json:"cause"`
}

func contextMenuAction(kind cef.EventKind) (string, bool) {
	switch kind {
	case cef.EventContextCopyImage:
		return "copy_image", true
	case cef.EventContextCopyImageAddress, cef.EventContextCopyLinkAddress:
		return "copy_text", true
	default:
		return "", false
	}
}

// routeContextMenuEvent handles browser-view context-menu actions and their
// renderer results before the ordinary tab observation/filtering path.
func (b *browserWiring) routeContextMenuEvent(ev cef.Event) {
	if ev.Kind == cef.EventContextClipboardResult {
		b.publishBrowserClipboardOutcome(ev)
		return
	}
	requestID := string(seam.NewOpaqueID())
	if ev.Kind == cef.EventContextSaveImage {
		err := b.adapter.host.ContextMenuStartDownload(ev.Handle, ev.ContextKind, requestID, ev.ContextTarget)
		if err != nil {
			b.log.Warn("cef.context_menu.download_dispatch", "module", string(seam.ModuleBrowser),
				"receipt", true, "operation_id", requestID, "handle", ev.Handle,
				"context_kind", ev.ContextKind, "decision", "rejected", "cause", "cef_start_download_refused")
		}
		return
	}
	action, ok := contextMenuAction(ev.Kind)
	if !ok {
		b.log.Warn("cef.context_menu.clipboard_dispatch", "module", string(seam.ModuleBrowser),
			"receipt", true, "operation_id", requestID, "handle", ev.Handle,
			"decision", "rejected", "cause", "unsupported_context_action")
		return
	}
	if ev.ContextKind == 2 {
		b.log.Warn("cef.context_menu.clipboard_dispatch", "module", string(seam.ModuleBrowser),
			"receipt", true, "operation_id", requestID, "handle", ev.Handle,
			"context_kind", ev.ContextKind, "action", action,
			"decision", "rejected", "cause", "shell_event_routed_elsewhere")
		return
	}
	if ev.ContextKind != 1 || b.adapter == nil {
		b.postClipboardOutcome(requestID, ev.Handle, action, "failed",
			"renderer_effect_unavailable")
		b.log.Warn("cef.context_menu.clipboard_dispatch", "module", string(seam.ModuleBrowser),
			"receipt", true, "operation_id", requestID, "handle", ev.Handle,
			"context_kind", ev.ContextKind, "action", action,
			"decision", "rejected", "cause", "unsupported_context_or_host_unavailable")
		return
	}
	if err := b.adapter.host.ContextMenuClipboard(ev.Handle, ev.ContextFrameID,
		requestID, action, ev.ContextTarget); err != nil {
		b.postClipboardOutcome(requestID, ev.Handle, action, "failed",
			"renderer_effect_unavailable")
		b.log.Warn("cef.context_menu.clipboard_dispatch", "module", string(seam.ModuleBrowser),
			"receipt", true, "operation_id", requestID, "handle", ev.Handle,
			"context_kind", ev.ContextKind, "action", action,
			"decision", "rejected", "cause", "renderer_effect_unavailable")
	}
}

func (b *browserWiring) publishBrowserClipboardOutcome(ev cef.Event) {
	result := ev.ClipboardResult
	b.postClipboardOutcome(result.RequestID, ev.Handle, result.Action,
		result.Outcome, result.Cause)
}

func (b *browserWiring) postClipboardOutcome(requestID string, handle cef.Handle,
	action, outcome, resultCause string) {
	payload := clipboardOutcomePayload{Action: action, Outcome: outcome, Cause: resultCause}
	var err error
	if b.router == nil {
		err = fmt.Errorf("bridge router unavailable")
	} else {
		err = b.router.PostClipboardOutcome(payload)
	}
	decision, cause := "published", resultCause
	if err != nil {
		decision, cause = "rejected", "page_channel_unavailable"
	}
	args := []any{"module", string(seam.ModuleBrowser), "receipt", true,
		"operation_id", requestID, "handle", handle, "request_id", requestID,
		"action", action, "outcome", outcome, "decision", decision, "cause", cause}
	if err != nil {
		b.log.Warn("cef.context_menu.clipboard_outcome", args...)
		return
	}
	b.log.Info("cef.context_menu.clipboard_outcome", args...)
}

// routeShellContextMenu observes the shell-owned CEF view, whose events are
// intentionally excluded from browserWiring's shared browser event stream.
func (w *windowStartup) routeShellContextMenu(host *cef.Host, handle cef.Handle, ev cef.Event) {
	if ev.Kind == cef.EventShellContextMenuNotice {
		w.postShellContextMenuNotice(handle, string(seam.NewOpaqueID()), ev.ContextMenuCause)
		return
	}
	if ev.Kind == cef.EventShellContextMenuCommand {
		w.routeShellContextMenuCommand(handle, ev)
		return
	}
	requestID := string(seam.NewOpaqueID())
	if ev.ContextKind != 2 {
		w.log.Warn("shell.context_menu.route", "module", string(seam.ModuleShell),
			"receipt", true, "operation_id", requestID, "handle", handle,
			"context_kind", ev.ContextKind, "decision", "rejected", "cause", "unexpected_shell_context")
		return
	}
	if ev.Kind == cef.EventContextSaveImage {
		if err := host.ContextMenuStartDownload(handle, ev.ContextKind, requestID, ev.ContextTarget); err != nil {
			w.log.Warn("shell.context_menu.download_dispatch", "module", string(seam.ModuleShell),
				"receipt", true, "operation_id", requestID, "handle", handle,
				"context_kind", ev.ContextKind, "decision", "rejected", "cause", "cef_start_download_refused")
			w.postShellContextMenuNotice(handle, requestID, "image_save_unavailable")
		}
		return
	}
	action, ok := contextMenuAction(ev.Kind)
	if !ok {
		w.log.Warn("shell.context_menu.route", "module", string(seam.ModuleShell),
			"receipt", true, "operation_id", requestID, "handle", handle,
			"context_kind", ev.ContextKind, "decision", "rejected", "cause", "unsupported_context_action")
		return
	}
	payload := clipboardRequestPayload{RequestID: requestID, Action: action}
	if action == "copy_image" {
		payload.Src = ev.ContextTarget
	} else {
		payload.Text = ev.ContextTarget
	}
	w.mu.Lock()
	if w.pendingClipboard == nil {
		w.pendingClipboard = make(map[string]string)
	}
	w.pendingClipboard[requestID] = action
	w.mu.Unlock()
	kind, body := bridge.Outbound(bridge.KindEvent, bridge.SchemaClipboardRequest, requestID, payload)
	if err := w.sh.PostToPage(kind, body); err != nil {
		w.mu.Lock()
		delete(w.pendingClipboard, requestID)
		w.mu.Unlock()
		w.log.Warn("shell.clipboard.request", "module", string(seam.ModuleShell),
			"receipt", true, "operation_id", requestID, "request_id", requestID,
			"action", action, "decision", "rejected", "cause", "page_channel_unavailable")
		return
	}
	w.log.Info("shell.clipboard.request", "module", string(seam.ModuleShell),
		"receipt", true, "operation_id", requestID, "request_id", requestID,
		"action", action, "decision", "published", "cause", "operator_context_menu")
}

func (w *windowStartup) postShellContextMenuNotice(handle cef.Handle, operationID, cause string) {
	if cause != "surface_missing" && cause != "surface_stale" && cause != "menu_item_add_failed" &&
		cause != "menu_model_unavailable" && cause != "image_save_unavailable" {
		cause = "menu_model_unavailable"
	}
	kind, body := bridge.Outbound(bridge.KindEvent, "shell.context_menu.notice", operationID,
		struct {
			Cause string `json:"cause"`
		}{Cause: cause})
	if w.sh == nil {
		w.log.Warn("shell.context_menu.surface_notice", "module", string(seam.ModuleShell),
			"receipt", true, "operation_id", operationID, "handle", handle,
			"decision", "rejected", "cause", "page_channel_unavailable")
		return
	}
	if err := w.sh.PostToPage(kind, body); err != nil {
		w.log.Warn("shell.context_menu.surface_notice", "module", string(seam.ModuleShell),
			"receipt", true, "operation_id", operationID, "handle", handle,
			"decision", "rejected", "cause", "page_channel_unavailable")
		return
	}
	w.log.Info("shell.context_menu.surface_notice", "module", string(seam.ModuleShell),
		"receipt", true, "operation_id", operationID, "handle", handle,
		"decision", "published", "cause", cause)
}

func shellMenuClipboardLabel(label string) bool {
	switch label {
	case "Copy message", "Copy as Markdown", "Copy code block", "Copy input", "Copy output":
		return true
	default:
		return false
	}
}

func (w *windowStartup) routeShellContextMenuCommand(handle cef.Handle, ev cef.Event) {
	token, index, label := ev.ContextFrameID, ev.ContextMenuIndex, ev.ContextTarget
	requestID := fmt.Sprintf("shell-context-menu-%d-%d", token, index)
	cause := "command_event_published"
	performed := token > 0 && index >= 0 && label != ""
	if !performed {
		cause = "menu_token_unavailable"
	}
	if performed {
		if shellMenuClipboardLabel(label) {
			w.mu.Lock()
			if w.pendingClipboard == nil {
				w.pendingClipboard = make(map[string]string)
			}
			w.pendingClipboard[requestID] = "copy_text"
			w.mu.Unlock()
		}
		payload := struct {
			Token int64 `json:"token"`
			Index int   `json:"index"`
		}{Token: token, Index: index}
		kind, body := bridge.Outbound(bridge.KindEvent, "shell.context_menu.command", requestID, payload)
		if w.sh == nil {
			w.mu.Lock()
			delete(w.pendingClipboard, requestID)
			w.mu.Unlock()
			performed = false
			cause = "page_channel_unavailable"
		} else if err := w.sh.PostToPage(kind, body); err != nil {
			w.mu.Lock()
			delete(w.pendingClipboard, requestID)
			w.mu.Unlock()
			performed = false
			cause = "page_channel_unavailable"
		}
	}
	args := []any{"module", string(seam.ModuleShell), "receipt", true,
		"operation_id", requestID, "handle", handle, "token", token,
		"index", index, "item_label", label, "performed", performed,
		"decision", map[bool]string{true: "published", false: "rejected"}[performed], "cause", cause}
	w.log.Info("shell.context_menu.command", args...)
}

func (w *windowStartup) acceptShellClipboardResult(result bridge.ClipboardResult) error {
	w.mu.Lock()
	action, ok := w.pendingClipboard[result.RequestID]
	if ok && action == result.Action {
		delete(w.pendingClipboard, result.RequestID)
	}
	w.mu.Unlock()
	if !ok || action != result.Action {
		return fmt.Errorf("clipboard result does not match a pending request")
	}
	return nil
}
