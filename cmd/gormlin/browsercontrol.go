package main

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/bridge"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func (b *browserWiring) BrowserControl(ctx context.Context, cmd bridge.BrowserControlEvent) (bridge.BrowserControlResult, error) {
	answerMetadata := cmd.Action == bridge.BrowserActionRecordAnswer || cmd.Action == bridge.BrowserActionCloseAnswer
	historyRead := cmd.Action == bridge.BrowserActionRetryHistory
	answerPalace := cmd.Action == bridge.BrowserActionSaveAnswerPalace || cmd.Action == bridge.BrowserActionAnswerPalaceState
	answerPrime := cmd.Action == bridge.BrowserActionPrepareAnswerPrime || cmd.Action == bridge.BrowserActionAnswerPrimeState
	libraryEdit := cmd.Action == bridge.BrowserActionBookmarkRemove || cmd.Action == bridge.BrowserActionHistoryRemove || cmd.Action == bridge.BrowserActionHistoryClear
	libraryAction := answerMetadata || historyRead || answerPalace || answerPrime || libraryEdit
	intervention := cmd.Action == "take_wheel" || cmd.Action == "stop_agent"
	owner := b.ownerSnapshot()
	b.mu.Lock()
	binding := browserTargetBinding{handle: b.activeHandle, targetID: b.targetID, generation: b.generation}
	result := bridge.BrowserControlResult{
		InputOwner: owner,
		Action:     cmd.Action, TargetID: b.targetID, Generation: b.generation,
		Attached: b.attached, URL: b.url, Title: b.title, Loading: b.loading,
		CanGoBack: b.canGoBack, CanGoForward: b.canGoForward,
		Observation: b.observationLocked(), Navigation: b.lastNavigation,
		Keyboard: b.lastKeyboard, SourceProgress: b.sourceProgressLocked(),
	}
	b.populateLibraryLocked(&result)
	// A new tab acts on no tab, so it stays available when none is attached.
	newTab := cmd.Action == bridge.BrowserActionNewTab || cmd.Action == bridge.BrowserActionNewSecureTab
	valid := cmd.Action == bridge.BrowserActionState || intervention || ((b.attached || newTab) && cmd.TargetID == b.targetID && cmd.Generation == b.generation)
	if valid && !intervention && !libraryAction && cmd.Action != bridge.BrowserActionState && cmd.ActiveTabID != "" && cmd.ActiveTabID != b.activeTabID {
		valid = false
	}
	targetCause := ""
	if !valid && newTab {
		targetCause = b.newTabTargetCauseLocked(cmd)
	}
	b.mu.Unlock()
	if !valid {
		result.Outcome = "rejected"
		result.ErrorCode = "invalid_target"
		if newTab {
			result.Error = "New tab refused: " + targetCause
			b.logNewTabRefused(result.ErrorCode, targetCause)
		}
		return result, nil
	}
	if cmd.Action == bridge.BrowserActionState {
		result.Outcome = "observed"
		return result, nil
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
		if newTab {
			result.Error = "New tab refused: input is owned by " + string(owner.State) + ", not the operator"
			b.logNewTabRefused(result.ErrorCode, "owner_state="+string(owner.State))
		}
		return result, nil
	}
	b.mu.Lock()
	unchanged := b.activeHandle == binding.handle && b.targetID == binding.targetID && b.generation == binding.generation
	b.mu.Unlock()
	if !unchanged {
		result.Outcome, result.ErrorCode = "rejected", "stale_target"
		if newTab {
			result.Error = "New tab refused: the active Browser tab changed while the request was checked"
			b.logNewTabRefused(result.ErrorCode, "active_tab_changed_during_check")
		}
		return result, nil
	}
	ctx = withBrowserTarget(cef.WithInputGuard(ctx, b.ownership.HumanGuard(owner.Revision)), binding)
	switch cmd.Action {
	case bridge.BrowserActionNewTab, bridge.BrowserActionNewSecureTab:
		_, err := b.createTabWith(ctx, b.newTabURL(cmd.URL, "control_"+string(cmd.Action), true), false, tabCreateOptions{secure: cmd.Action == bridge.BrowserActionNewSecureTab})
		if err != nil {
			result.Outcome, result.ErrorCode, result.Error = "rejected", "tab_create_failed", err.Error()
			b.logNewTabRefused(result.ErrorCode, err.Error())
			return result, nil
		}
		result.Outcome = "accepted"
	case bridge.BrowserActionCloseTab:
		navigation, err := b.closeTab(ctx, cmd.TabID)
		if err != nil {
			result.Outcome, result.ErrorCode, result.Error = "rejected", "tab_close_failed", err.Error()
			return result, nil
		}
		if navigation != nil {
			result.Navigation = navigation
			result.Outcome, result.ErrorCode = seam.BrowserControlOutcome(navigation.Outcome), navigation.ErrorCode
		} else {
			result.Outcome = "accepted"
		}
	case bridge.BrowserActionSwitchTab:
		if err := b.switchTab(ctx, cmd.TabID); err != nil {
			result.Outcome, result.ErrorCode, result.Error = "rejected", "tab_switch_failed", err.Error()
			return result, nil
		}
		result.Outcome = "accepted"
	case bridge.BrowserActionReopenClosedTab:
		if err := b.reopenClosedTab(ctx); err != nil {
			result.Outcome, result.ErrorCode, result.Error = "rejected", "tab_reopen_failed", err.Error()
			return result, nil
		}
		result.Outcome = "accepted"
	case bridge.BrowserActionSetTabPinned:
		if err := b.setTabPinned(cmd.TabID, cmd.Pinned != nil && *cmd.Pinned); err != nil {
			result.Outcome, result.ErrorCode, result.Error = "rejected", "tab_pin_failed", err.Error()
			return result, nil
		}
		result.Outcome = "accepted"
	case bridge.BrowserActionMoveTab:
		if err := b.moveTab(cmd.TabID, *cmd.ToIndex); err != nil {
			result.Outcome, result.ErrorCode, result.Error = "rejected", "tab_move_failed", err.Error()
			return result, nil
		}
		result.Outcome = "accepted"
	case bridge.BrowserActionCloseOtherTabs, bridge.BrowserActionFind, bridge.BrowserActionStopFind,
		bridge.BrowserActionDownloadOpen, bridge.BrowserActionDownloadShow,
		bridge.BrowserActionDownloadCancel, bridge.BrowserActionDownloadClear,
		bridge.BrowserActionDownloadPause, bridge.BrowserActionDownloadResume,
		bridge.BrowserActionPageZoomIn, bridge.BrowserActionPageZoomOut, bridge.BrowserActionPageZoomReset:
		if code, err := b.controlChrome(ctx, cmd); err != nil {
			result.Outcome, result.ErrorCode, result.Error = "rejected", code, err.Error()
			return result, nil
		}
		result.Outcome = "accepted"
	case bridge.BrowserActionPagePermissionAllowOnce, bridge.BrowserActionPagePermissionAlways,
		bridge.BrowserActionPagePermissionBlock, bridge.BrowserActionPagePermissionDismiss:
		if code, err := b.decidePagePermission(ctx, cmd); err != nil {
			result.Outcome, result.ErrorCode, result.Error = "rejected", code, err.Error()
			return result, nil
		}
		result.Outcome = "accepted"
	case bridge.BrowserActionJSDialogAccept, bridge.BrowserActionJSDialogDismiss:
		if code, err := b.decideJSDialog(cmd); err != nil {
			result.Outcome, result.ErrorCode, result.Error = "rejected", code, err.Error()
			return result, nil
		}
		result.Outcome = "accepted"
	case bridge.BrowserActionPagePermissionForget:
		if err := b.forgetPagePermission(ctx, cmd.Origin, cmd.Permission); err != nil {
			result.Outcome, result.ErrorCode, result.Error = "rejected", "page_permission_store_failed", err.Error()
			return result, nil
		}
		result.Outcome = "accepted"
	case bridge.BrowserActionToggleBookmark:
		if err := b.toggleBookmark(); err != nil {
			result.Outcome, result.ErrorCode, result.Error = "rejected", "bookmark_failed", err.Error()
			return result, nil
		}
		result.Outcome = "accepted"
	default:
		r := b.issueNavigation(tools.WithOrigin(ctx, b.toolbarOrigin), string(cmd.Action), cmd.URL)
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
