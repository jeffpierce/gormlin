package main

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/bridge"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func (b *browserWiring) BrowserControl(ctx context.Context, cmd bridge.BrowserControlEvent) (bridge.BrowserControlResult, error) {
	if cmd.Action == bridge.BrowserActionStop {
		return b.stopSelectedBrowserLoad(ctx), nil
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
	libraryAction := answerMetadata || historyRead || answerPalace || answerPrime || libraryEdit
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
	valid := cmd.Action == bridge.BrowserActionState || intervention || ((b.attached || newTab || dialogAnswer || nongrantingReply || switchRecovery) && cmd.TargetID == b.targetID && cmd.Generation == b.generation)
	if valid && !dialogAnswer && !nongrantingReply && !intervention && !libraryAction && cmd.Action != bridge.BrowserActionState && cmd.ActiveTabID != "" && cmd.ActiveTabID != b.activeTabID {
		valid = false
	}
	targetCause := ""
	if !valid {
		targetCause = b.controlTargetCauseLocked(cmd, newTab)
	}
	b.mu.Unlock()
	result.SessionSave = b.sessionSaveStatus()
	if persistenceAction(string(cmd.Action)) {
		return b.controlPersistence(ctx, cmd, result), nil
	}
	if cmd.Action == "retry_close" {
		if cmd.TargetID != result.TargetID || cmd.Generation != result.Generation {
			result.Outcome = "rejected"
			result.ErrorCode = "stale_target"
			return result, nil
		}
		if b.adapter != nil && b.adapter.host != nil && b.adapter.host.RetryShutdown() {
			result.Outcome = "accepted"
		} else {
			result.Outcome = "rejected"
			result.ErrorCode = "close_attempt_gone"
		}
		return result, nil
	}
	if !valid {
		result.Outcome = "rejected"
		result.ErrorCode = "invalid_target"
		if newTab {
			result.Error = "New tab refused: " + targetCause
		}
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
	if (dialogAnswer || nongrantingReply) && (closing || owner.State == "human") {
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
	if b.ownership == nil || owner.State != "human" {
		result.Outcome = "rejected"
		result.ErrorCode = "human_does_not_own_input"
		result.Error = ownerRefusalText(owner.State)
		if newTab {
			result.Error = "New tab refused: " + result.Error
		}
		b.logControlRefused(cmd, binding, owner, result.ErrorCode, "owner_state="+string(owner.State))
		return result, nil
	}
	b.mu.Lock()
	unchanged := b.activeHandle == binding.handle && b.targetID == binding.targetID && b.generation == binding.generation
	admissionErr := b.admitOrdinaryMutationLocked(ctx)
	b.mu.Unlock()
	if admissionErr != nil && !bridge.CloseSafeBrowserAction(cmd.Action) {
		result.Outcome, result.ErrorCode, result.Error = "rejected", "browser_closing", admissionErr.Error()
		return result, nil
	}
	if !unchanged {
		result.Outcome, result.ErrorCode = "rejected", "stale_target"
		if newTab {
			result.Error = "New tab refused: the active Browser tab changed while the request was checked"
		}
		b.logControlRefused(cmd, binding, owner, result.ErrorCode, "active_tab_changed_during_check")
		return result, nil
	}
	reject := func(code string, err error) (bridge.BrowserControlResult, error) {
		result.Outcome, result.ErrorCode, result.Error = "rejected", code, err.Error()
		b.logControlRefused(cmd, binding, owner, code, err.Error())
		return result, nil
	}
	ctx = withBrowserTarget(cef.WithInputGuard(ctx, b.ownership.HumanGuard(owner.Revision)), binding)
	switch cmd.Action {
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
