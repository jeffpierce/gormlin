package main

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// BrowserControl runs one operator control from the Browser chrome. A control
// acts on the tab showing when it arrives and never waits on, or is refused by,
// browser input ownership: while an agent drives, the person's click acts at
// once and the driving operation is told so on its next browser call
// (gormlin:189). Only a missing page or a closing browser refuses it.
func (b *browserWiring) BrowserControl(ctx context.Context, cmd bridge.BrowserControlEvent) (bridge.BrowserControlResult, error) {
	if cmd.Action == bridge.BrowserActionStop {
		return b.stopSelectedBrowserLoad(ctx, cmd), nil
	}
	if !bridge.CloseSafeBrowserAction(cmd.Action) {
		finish, err := b.retainOrdinaryWork(ctx)
		if err != nil {
			return bridge.BrowserControlResult{Action: cmd.Action, Outcome: "rejected", ErrorCode: "browser_closing", Error: err.Error()}, nil
		}
		defer finish()
	}
	answerMetadata := cmd.Action == bridge.BrowserActionRecordAnswer || cmd.Action == bridge.BrowserActionCloseAnswer
	historyRead := cmd.Action == bridge.BrowserActionRetryHistory
	answerPalace := cmd.Action == bridge.BrowserActionSaveAnswerPalace || cmd.Action == bridge.BrowserActionAnswerPalaceState
	answerPrime := cmd.Action == bridge.BrowserActionPrepareAnswerPrime || cmd.Action == bridge.BrowserActionAnswerPrimeState
	libraryEdit := cmd.Action == bridge.BrowserActionBookmarkRemove || cmd.Action == bridge.BrowserActionHistoryRemove || cmd.Action == bridge.BrowserActionHistoryClear
	intervention := cmd.Action == "take_wheel" || cmd.Action == "stop_agent"
	dialogAnswer := cmd.Action == bridge.BrowserActionJSDialogAccept || cmd.Action == bridge.BrowserActionJSDialogDismiss
	nongrantingReply := cmd.Action == bridge.BrowserActionPagePermissionDismiss
	owner := b.ownerSnapshot()
	b.mu.Lock()
	binding := browserTargetBinding{handle: b.activeHandle, targetID: b.targetID, generation: b.generation}
	result := bridge.BrowserControlResult{
		Close:         b.closeStatus,
		CloseRevision: b.closeRevision,
		InputOwner:    owner,
		Action:        cmd.Action, TargetID: b.targetID, Generation: b.generation,
		Attached: b.attached, URL: b.url, Title: b.title, Loading: b.loading,
		CanGoBack: b.canGoBack, CanGoForward: b.canGoForward,
		Observation: b.observationLocked(), Navigation: b.lastNavigation,
		Keyboard: b.lastKeyboard, SourceProgress: b.sourceProgressLocked(),
	}
	b.populateLibraryLocked(&result)
	// A new tab acts on no tab, so it stays available when none is attached.
	newTab := cmd.Action == bridge.BrowserActionNewTab || cmd.Action == bridge.BrowserActionNewSecureTab
	closing := b.shuttingDown || b.workClosing
	switchRecovery := false
	if cmd.Action == bridge.BrowserActionSwitchTab && !closing {
		tab := b.tabByIDLocked(cmd.TabID)
		switchRecovery = tab != nil && tab.Key.Valid()
	}
	targetAvailable := b.attached || newTab || dialogAnswer || nongrantingReply || switchRecovery
	valid := cmd.Action == bridge.BrowserActionState || intervention || targetAvailable
	targetCause := ""
	if !valid {
		targetCause = b.controlTargetCauseLocked()
	}
	b.mu.Unlock()
	result.SessionSave = b.sessionSaveStatus()
	if persistenceAction(string(cmd.Action)) {
		return b.controlPersistence(ctx, cmd, result), nil
	}
	if cmd.Action == "retry_close" {
		if b.adapter != nil && b.adapter.host != nil && b.adapter.host.RetryShutdown() {
			result.Outcome = "accepted"
		} else {
			result.Outcome = "rejected"
			result.ErrorCode = "close_attempt_gone"
		}
		return result, nil
	}
	if !valid {
		result.Outcome, result.ErrorCode, result.Error = "rejected", "browser_not_attached", targetCause
		b.logControlRefused(cmd, binding, owner, result.ErrorCode, targetCause)
		return result, nil
	}
	if cmd.Action == bridge.BrowserActionState {
		result.Outcome = "observed"
		return result, nil
	}
	if closing && !dialogAnswer && !intervention && cmd.Action != bridge.BrowserActionPagePermissionDismiss {
		result.Outcome, result.ErrorCode = "rejected", "browser_closing"
		return result, nil
	}
	if (dialogAnswer || nongrantingReply) && closing {
		return b.controlRetainedPrompt(ctx, cmd, result), nil
	}
	if historyRead {
		return b.controlHistory(ctx, cmd, result), nil
	}
	if libraryEdit {
		return b.controlLibraryEdit(ctx, cmd, result), nil
	}
	if answerPalace {
		return b.controlAnswerPalace(ctx, cmd, result), nil
	}
	if answerPrime {
		return b.controlAnswerPrime(ctx, cmd, result), nil
	}
	if answerMetadata {
		return b.controlAnswerReference(ctx, cmd, result), nil
	}
	if ownershipAction(string(cmd.Action)) {
		return b.controlOwnership(ctx, cmd, result), nil
	}
	// The control acts on the tab showing now, read here, not on one the page named.
	b.mu.Lock()
	binding = browserTargetBinding{handle: b.activeHandle, targetID: b.targetID, generation: b.generation}
	tabID := cmd.TabID
	if tabID == "" {
		tabID = b.activeTabID
	}
	admissionErr := b.admitOrdinaryMutationLocked(ctx)
	b.mu.Unlock()
	if admissionErr != nil && !bridge.CloseSafeBrowserAction(cmd.Action) {
		result.Outcome, result.ErrorCode, result.Error = "rejected", "browser_closing", admissionErr.Error()
		return result, nil
	}
	marked := b.operatorActed(cmd.Action, tabID)
	defer func() { b.logControlActed(cmd, tabID, owner, marked, result) }()
	reject := func(code string, err error) (bridge.BrowserControlResult, error) {
		result.Outcome, result.ErrorCode, result.Error = "rejected", code, err.Error()
		b.logControlRefused(cmd, binding, owner, code, err.Error())
		return result, nil
	}
	ctx = withBrowserTarget(ctx, binding)
	switch cmd.Action {
	case seam.BrowserActionSetPrivatePopupBlocking, seam.BrowserActionAllowPrivatePopups:
		if err := b.controlPrivatePopupPolicy(ctx, cmd); err != nil {
			return reject("private_popup_setting_refused", err)
		}
		result.Outcome = "accepted"
	case seam.BrowserActionSetPrivateAgentAccess:
		if cmd.AgentReadable == nil {
			return reject("private_agent_access_refused", errPrivateAccessValueRequired)
		}
		if err := b.setPrivateAgentAccess(tabID, *cmd.AgentReadable); err != nil {
			return reject("private_agent_access_refused", err)
		}
		result.Outcome = "accepted"
	case bridge.BrowserActionNewTab, bridge.BrowserActionNewSecureTab:
		_, err := b.createTabWith(ctx, b.newTabURL(cmd.URL, "control_"+string(cmd.Action), true), false, tabCreateOptions{secure: cmd.Action == bridge.BrowserActionNewSecureTab})
		if err != nil {
			return reject("tab_create_failed", err)
		}
		result.Outcome = "accepted"
	case bridge.BrowserActionCloseTab:
		navigation, err := b.closeTab(ctx, cmd.TabID)
		if err != nil {
			return reject("tab_close_failed", err)
		}
		if navigation != nil {
			result.Navigation = navigation
			result.Outcome, result.ErrorCode = seam.BrowserControlOutcome(navigation.Outcome), navigation.ErrorCode
		} else {
			result.Outcome = "accepted"
		}
	case bridge.BrowserActionSwitchTab:
		if err := b.switchTab(ctx, cmd.TabID); err != nil {
			return reject("tab_switch_failed", err)
		}
		result.Outcome = "accepted"
	case bridge.BrowserActionReopenClosedTab:
		if err := b.reopenClosedTab(ctx); err != nil {
			return reject("tab_reopen_failed", err)
		}
		result.Outcome = "accepted"
	case bridge.BrowserActionSetTabPinned:
		if err := b.setTabPinnedContext(ctx, cmd.TabID, cmd.Pinned != nil && *cmd.Pinned); err != nil {
			return reject("tab_pin_failed", err)
		}
		result.Outcome = "accepted"
	case bridge.BrowserActionMoveTab:
		if err := b.moveTabContext(ctx, cmd.TabID, *cmd.ToIndex); err != nil {
			return reject("tab_move_failed", err)
		}
		result.Outcome = "accepted"
	case bridge.BrowserActionCloseOtherTabs, bridge.BrowserActionFind, bridge.BrowserActionStopFind,
		bridge.BrowserActionDownloadOpen, bridge.BrowserActionDownloadShow,
		bridge.BrowserActionDownloadCancel, bridge.BrowserActionDownloadClear,
		bridge.BrowserActionDownloadPause, bridge.BrowserActionDownloadResume,
		bridge.BrowserActionPageZoomIn, bridge.BrowserActionPageZoomOut, bridge.BrowserActionPageZoomReset:
		if code, err := b.controlChrome(ctx, cmd); err != nil {
			return reject(code, err)
		}
		result.Outcome = "accepted"
	case bridge.BrowserActionPagePermissionAllowOnce, bridge.BrowserActionPagePermissionAlways,
		bridge.BrowserActionPagePermissionBlock, bridge.BrowserActionPagePermissionDismiss, bridge.BrowserActionPagePermissionReconcile:
		if code, err := b.decidePagePermission(ctx, cmd); err != nil {
			if code == "app_link_handoff_unconfirmed" || code == "page_permission_answer_unconfirmed" {
				result.Outcome, result.ErrorCode, result.Error = seam.BrowserOutcomeEffectInterrupted, code, err.Error()
				return result, nil
			}
			return reject(code, err)
		}
		result.Outcome = "accepted"
	case bridge.BrowserActionJSDialogAccept, bridge.BrowserActionJSDialogDismiss:
		if code, err := b.decideJSDialog(cmd); err != nil {
			if code == "js_dialog_answer_unconfirmed" {
				result.Outcome, result.ErrorCode, result.Error = seam.BrowserOutcomeEffectInterrupted, code, err.Error()
				return result, nil
			}
			return reject(code, err)
		}
		result.Outcome = "accepted"
	case bridge.BrowserActionPagePermissionForget:
		if err := b.forgetPagePermission(ctx, cmd.Origin, cmd.Permission); err != nil {
			return reject("page_permission_store_failed", err)
		}
		result.Outcome = "accepted"
	case bridge.BrowserActionOpenLocationSettings:
		if err := b.openLocationSettings(); err != nil {
			return reject("location_settings_unavailable", err)
		}
		result.Outcome = "accepted"
	case bridge.BrowserActionBookmarkAdd:
		if err := b.addBookmarkContext(ctx, "browser_chrome"); err != nil {
			return reject("bookmark_failed", err)
		}
		result.Outcome = "accepted"
	default:
		r := b.issueNavigation(withNavigationCause(tools.WithOrigin(ctx, b.toolbarOrigin), "toolbar_navigate"), string(cmd.Action), cmd.URL)
		result.Navigation = &r
		result.Outcome, result.ErrorCode = seam.BrowserControlOutcome(r.Outcome), r.ErrorCode
	}
	b.mu.Lock()
	result.Attached, result.TargetID, result.Generation = b.attached, b.targetID, b.generation
	result.URL, result.Title, result.Loading = b.url, b.title, b.loading
	result.CanGoBack, result.CanGoForward = b.canGoBack, b.canGoForward
	result.InputOwner = b.ownerSnapshot()
	b.populateLibraryLocked(&result)
	b.mu.Unlock()
	return result, nil
}
