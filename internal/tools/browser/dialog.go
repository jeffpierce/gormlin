package browser

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// CodeDialog: the page is blocked in a JavaScript dialog, so a page action
// cannot run until handle_dialog answers it.
const CodeDialog = "ERR-BROWSER-DIALOG"

// DialogInfo is the alert, confirm, prompt or beforeunload dialog a tab's page
// is blocked in. Message is page content (bounded) and reaches the agent only
// through a framed result; Truncated says the page sent more.
type DialogInfo struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Origin      string `json:"origin"`
	Message     string `json:"message"`
	Truncated   bool   `json:"truncated,omitempty"`
	DefaultText string `json:"default_text,omitempty"`
	// PageURL is the page that raised it, which for a popup is not the tab's.
	PageURL string `json:"-"`
}

// DialogReceipt reports a dialog answer the tab owner carried out or refused.
type DialogReceipt struct {
	OperationID       seam.OpaqueID       `json:"-"`
	ParentOperationID seam.OpaqueID       `json:"-"`
	ToolCallID        string              `json:"-"`
	ConfigRevision    seam.ConfigRevision `json:"-"`
	Action            string              `json:"action"` // "accept" or "dismiss"
	DialogID          string              `json:"-"`
	TabID             string              `json:"tab_id"`
	Kind              string              `json:"kind"`
	Outcome           string              `json:"outcome"` // "done" or "rejected"
	ErrorCode         string              `json:"error_code,omitempty"`
	Error             string              `json:"error,omitempty"`
}

// DialogAnswer answers the pending dialog with this id: accept is OK, text is a
// prompt's input. The context already carries the ownership admission.
type DialogAnswer func(ctx context.Context, dialogID string, accept bool, text string) DialogReceipt

// pageActions are the actions that need the page's JavaScript to run.
func pageAction(action string) bool {
	switch action {
	case "read_page", "read_accessibility_tree", "audit_accessibility", "measure_contrast",
		"click_selector", "type_into_selector", "scroll", "screenshot", "select_option", "evaluate":
		return true
	}
	return false
}

// activeDialog is the dialog the active tab's page is blocked in, if any.
func (f *Family) activeDialog() (TabInfo, *DialogInfo) {
	if f.ListTabs == nil {
		return TabInfo{}, nil
	}
	list := f.ListTabs()
	for _, tab := range list.Tabs {
		if tab.ID == list.ActiveTabID && tab.Dialog != nil {
			return tab, tab.Dialog
		}
	}
	return TabInfo{}, nil
}

// refuseBlockedPage refuses a page action while the active tab has a pending
// dialog; the error names the kind and origin and how to clear it, never the
// page's own message.
func (f *Family) refuseBlockedPage(ctx context.Context, action string) error {
	tab, dialog := f.activeDialog()
	if dialog == nil {
		return nil
	}
	slog.WarnContext(ctx, "browser action refused: page blocked in a dialog", "module", FamilyModule, "receipt", true,
		"action", action, "tab_id", tab.ID, "dialog_id", dialog.ID, "dialog_kind", dialog.Kind,
		"effect", "page_action_not_dispatched")
	return newError(CodeDialog, action, fmt.Sprintf("the page is blocked in a JavaScript %s dialog from %s; "+
		"call list_tabs to read it, then handle_dialog with dialog_action accept or dismiss", dialog.Kind, dialog.Origin), nil)
}

func (f *Family) handleDialog(ctx context.Context, params map[string]any) (tools.ToolResult, error) {
	const action = "handle_dialog"
	choice := stringParam(params, "dialog_action")
	if choice != "accept" && choice != "dismiss" {
		return tools.ToolResult{}, newError(CodeUnknown, action, "dialog_action must be accept or dismiss", nil)
	}
	if f.AnswerDialog == nil || f.ListTabs == nil {
		return tools.ToolResult{}, newError(CodeUnknown, action, "dialog owner is unavailable", nil)
	}
	list := f.ListTabs()
	tabID := stringParam(params, "tab_id")
	if tabID == "" {
		tabID = list.ActiveTabID
	}
	var dialog *DialogInfo
	for _, tab := range list.Tabs {
		if tab.ID == tabID {
			dialog = tab.Dialog
		}
	}
	if dialog == nil {
		return tools.ToolResult{}, newError(CodeUnknown, action, "no JavaScript dialog is waiting on that tab", nil)
	}
	receipt := f.AnswerDialog(ctx, dialog.ID, choice == "accept", stringParam(params, "text"))
	slog.InfoContext(ctx, "browser dialog answer settled", "module", FamilyModule, "receipt", true,
		"operation_id", receipt.OperationID, "action", choice, "tab_id", tabID, "dialog_id", receipt.DialogID,
		"dialog_kind", receipt.Kind, "outcome", receipt.Outcome, "error_code", receipt.ErrorCode)
	result, err := tools.JSONResult(receipt)
	if err != nil {
		return result, err
	}
	result.IsError = receipt.Outcome != "done"
	return frameToolResult(ctx, NewWebContentSecurity("browser."+action), result)
}
