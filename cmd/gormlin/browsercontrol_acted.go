package main

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// operatorActed marks the operation driving the browser, if any, before the
// person's control acts: its next browser tool call is told the person used
// the browser (operator_took_over) instead of acting on a page it no longer
// sees. Controls that leave the page as it was (downloads, saving a bookmark,
// site settings) mark nothing. It returns the marked operation.
func (b *browserWiring) operatorActed(action seam.BrowserControlAction, tabID string) seam.OpaqueID {
	if b.ownership == nil || !controlMovesPage(action) {
		return ""
	}
	return b.markOperatorBrowserAction(string(action), tabID)
}

func (b *browserWiring) markOperatorBrowserAction(action, tabID string) seam.OpaqueID {
	operation := b.ownership.MarkOperatorActed(action, tabID)
	var handle cef.Handle
	b.mu.Lock()
	if tab := b.tabByIDLocked(tabID); tab != nil && (operation == "" || tab.siteAgentOperation == operation) {
		handle = tab.Handle
		tab.siteAgentOperation, tab.siteAgentID, tab.siteAgentDone = "", "", nil
	}
	b.mu.Unlock()
	if handle != 0 {
		b.restoreSiteWorkerBypass(handle, "operator_took_over")
	}
	return operation
}

func controlMovesPage(action seam.BrowserControlAction) bool {
	switch action {
	case bridge.BrowserActionDownloadOpen, bridge.BrowserActionDownloadShow, bridge.BrowserActionDownloadCancel,
		bridge.BrowserActionDownloadClear, bridge.BrowserActionDownloadPause, bridge.BrowserActionDownloadResume,
		bridge.BrowserActionBookmarkAdd, bridge.BrowserActionPagePermissionForget, bridge.BrowserActionOpenLocationSettings:
		return false
	}
	return true
}

// logControlActed is the receipt for an operator browser control that ran:
// which control, on which tab, whether an agent was driving (and which
// operation was marked), and what came of it.
func (b *browserWiring) logControlActed(cmd bridge.BrowserControlEvent, tabID string, owner seam.BrowserOwnership, marked seam.OpaqueID, result bridge.BrowserControlResult) {
	driving := owner.Owner != nil && (owner.State == seam.BrowserOwnerAgent || owner.State == seam.BrowserOwnerTransition)
	b.log.Info("browser.control acted", "module", string(seam.ModuleBrowser), "receipt", true, "who", "operator",
		"control", string(cmd.Action), "tab_id", tabID, "agent_driving", driving || marked != "", "marked_operation_id", marked,
		"owner_state", string(owner.State), "outcome", string(result.Outcome), "error_code", result.ErrorCode,
		"target_id", result.TargetID, "generation", result.Generation)
}

// takeOperatorMark hands the browser tool family the mark the person's last
// control left for this operation, once (browsertools.Family.TakeOperatorMark).
func (b *browserWiring) takeOperatorMark(ctx context.Context, action string, refused bool) (string, bool) {
	if b.ownership == nil {
		return "", false
	}
	return b.ownership.TakeOperatorMark(tools.ExecutionContextFrom(ctx).OperationID, action, refused)
}
