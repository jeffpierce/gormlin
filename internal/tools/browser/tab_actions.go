package browser

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// TabInfo is one open tab. URL and Title come from the page.
type TabInfo struct {
	ID      string `json:"id"`
	URL     string `json:"url"`
	Title   string `json:"title"`
	Loading bool   `json:"loading"`
	Pinned  bool   `json:"pinned"`
	Active  bool   `json:"active"`
	// Dialog is the JavaScript dialog this tab's page is blocked in, if any.
	Dialog *DialogInfo `json:"dialog,omitempty"`
}

// TabList is the tab strip in display order.
type TabList struct {
	TargetID    string    `json:"target_id"`
	Generation  uint64    `json:"generation"`
	ActiveTabID string    `json:"active_tab_id"`
	Tabs        []TabInfo `json:"tabs"`
}

// TabChangeReceipt reports a switch or close the tab owner carried out or refused.
type TabChangeReceipt struct {
	OperationID       seam.OpaqueID       `json:"operation_id"`
	ParentOperationID seam.OpaqueID       `json:"parent_operation_id"`
	ToolCallID        string              `json:"tool_call_id"`
	ConfigRevision    seam.ConfigRevision `json:"config_revision"`
	Action            string              `json:"action"`
	TabID             string              `json:"tab_id"`
	Outcome           string              `json:"outcome"` // native close: done/pending/rejected; final Home: actual navigation outcome
	ErrorCode         string              `json:"error_code,omitempty"`
	Error             string              `json:"error,omitempty"`
	ActiveTabID       string              `json:"active_tab_id"`
	// Navigation is set when closing the last tab navigated it to the Home page instead.
	Navigation *seam.BrowserNavigationReceipt `json:"navigation,omitempty"`
}

type ListTabs func() TabList

// TabChange switches to or closes the tab with the given id; the receipt says what happened.
type TabChange func(ctx context.Context, tabID string) TabChangeReceipt

func (f *Family) listTabs(ctx context.Context) (tools.ToolResult, error) {
	if f.ListTabs == nil {
		return tools.ToolResult{}, newError(CodeUnknown, "list_tabs", "tab owner is unavailable", nil)
	}
	list := f.ListTabs()
	slog.InfoContext(ctx, "browser tabs listed", "module", FamilyModule, "tabs", len(list.Tabs),
		"active_tab_id", list.ActiveTabID, "target_id", list.TargetID, "generation", list.Generation)
	result, err := tools.JSONResult(list)
	if err != nil {
		return result, err
	}
	return frameToolResult(ctx, NewWebContentSecurity("browser.list_tabs"), result)
}

func (f *Family) changeTab(ctx context.Context, action string, params map[string]any) (tools.ToolResult, error) {
	tabID, err := requireString(params, "tab_id")
	if err != nil {
		return tools.ToolResult{}, newError(CodeUnknown, action, err.Error(), nil)
	}
	change := f.SwitchTab
	if action == "close_tab" {
		change = f.CloseTab
	}
	if change == nil {
		return tools.ToolResult{}, newError(CodeUnknown, action, "tab owner is unavailable", nil)
	}
	receipt := change(ctx, tabID)
	slog.InfoContext(ctx, "browser tab change settled", "module", FamilyModule, "receipt", true,
		"operation_id", receipt.OperationID, "action", action, "tab_id", tabID, "outcome", receipt.Outcome,
		"error_code", receipt.ErrorCode, "active_tab_id", receipt.ActiveTabID)
	result, err := tools.JSONResult(receipt)
	if err != nil {
		return result, err
	}
	result.IsError = receipt.Outcome != "done" && receipt.Outcome != "issued"
	return frameToolResult(ctx, NewWebContentSecurity("browser."+action), result)
}
