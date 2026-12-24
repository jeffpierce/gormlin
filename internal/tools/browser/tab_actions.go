package browser

import (
	"context"
	"log/slog"
	"slices"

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
	// Withheld says why a tab showing a protected local file has no address or title.
	Withheld string `json:"withheld,omitempty"`
}

const protectedPageWithheld = "This tab shows a local file the operator's permission rules protect."

// TabList is the tab strip in display order.
type TabList struct {
	TargetID    string    `json:"-"`
	Generation  uint64    `json:"-"`
	ActiveTabID string    `json:"active_tab_id"`
	Tabs        []TabInfo `json:"tabs"`
}

// TabChangeReceipt reports a switch or close the tab owner carried out or refused.\n// The ids and revisions are for the log; the agent sees what happened.
type TabChangeReceipt struct {
	OperationID       seam.OpaqueID       `json:"-"`
	ParentOperationID seam.OpaqueID       `json:"-"`
	ToolCallID        string              `json:"-"`
	ConfigRevision    seam.ConfigRevision `json:"-"`
	Action            string              `json:"action"`
	TabID             string              `json:"tab_id"`
	Outcome           string              `json:"outcome"` // native close: done/pending/rejected; final Home: actual navigation outcome
	ErrorCode         string              `json:"error_code,omitempty"`
	Error             string              `json:"error,omitempty"`
	ActiveTabID       string              `json:"active_tab_id"`
	// Navigation is set when closing the last tab navigated it to the Home page instead.
	Navigation *seam.BrowserNavigationReceipt `json:"-"`
}

type ListTabs func() TabList

// TabChange switches to or closes the tab with the given id; the receipt says what happened.
type TabChange func(ctx context.Context, tabID string) TabChangeReceipt

func (f *Family) listTabs(ctx context.Context) (tools.ToolResult, error) {
	if f.ListTabs == nil {
		return tools.ToolResult{}, newError(CodeUnknown, "list_tabs", "tab owner is unavailable", nil)
	}
	list := f.ListTabs()
	list.Tabs = slices.Clone(list.Tabs)
	pagesWithheld := 0
	for i := range list.Tabs {
		tab := &list.Tabs[i]
		readable := mayRead(ctx, tab.URL)
		if tab.Dialog != nil && (!readable || !mayRead(ctx, tab.Dialog.PageURL)) {
			// It can be answered; its text is the page's.
			tab.Dialog = &DialogInfo{ID: tab.Dialog.ID, Kind: tab.Dialog.Kind}
		}
		if !readable {
			tab.URL, tab.Title, tab.Withheld = "", "", protectedPageWithheld
			pagesWithheld++
		}
	}
	slog.InfoContext(ctx, "browser tabs listed", "module", FamilyModule, "tabs", len(list.Tabs),
		"active_tab_id", list.ActiveTabID, "target_id", list.TargetID, "generation", list.Generation,
		"local_pages_withheld", pagesWithheld)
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
		"error_code", receipt.ErrorCode, "active_tab_id", receipt.ActiveTabID,
		"navigated_home", receipt.Navigation != nil)
	view := struct {
		TabChangeReceipt
		// Closing the last tab sends it home; the agent sees where it went.
		Navigation *navigationResult `json:"navigation,omitempty"`
	}{TabChangeReceipt: receipt}
	if receipt.Navigation != nil {
		nav := viewNavigation(ctx, *receipt.Navigation)
		view.Navigation = &nav
	}
	result, err := tools.JSONResult(view)
	if err != nil {
		return result, err
	}
	result.IsError = receipt.Outcome != "done" && receipt.Outcome != "issued"
	return frameToolResult(ctx, NewWebContentSecurity("browser."+action), result)
}
