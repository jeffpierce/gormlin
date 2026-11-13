package main

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const localBrowserHomeURL = "gormlin://home/"

func (b *browserWiring) populateLibraryLocked(result *bridge.BrowserControlResult) {
	result.Tabs = b.tabSnapshotsLocked()
	result.ActiveTabID = b.activeTabID
	result.HistoryStatus = b.historyStatus
	result.History = append([]seam.BrowserHistoryEntry(nil), b.history...)
	result.Bookmarks = append([]seam.BrowserBookmark(nil), b.bookmarks...)
	result.Answers = append([]seam.BrowserAnswerReference(nil), b.answers...)
	b.populateChromeLocked(result)
	result.Secure = b.secureStatus()
}
func (b *browserWiring) switchTab(ctx context.Context, tabID string) error {
	b.presentationMu.Lock()
	b.mu.Lock()
	var target *browserTabState
	for _, tab := range b.tabs {
		if tab.ID == tabID {
			target = tab
			break
		}
	}
	if target == nil {
		b.mu.Unlock()
		b.presentationMu.Unlock()
		return fmt.Errorf("browser tab not found")
	}
	old := b.activeHandle
	oldID := b.activeTabID
	if old == target.Handle {
		b.mu.Unlock()
		b.presentationMu.Unlock()
		return nil
	}
	host := b.adapter.host
	rect, visible, occlusions := b.stageRect, b.stageVisible, cloneStageOcclusions(b.stageOcclusions)
	b.mu.Unlock()
	if err := host.Show(old, false); err != nil {
		b.presentationMu.Unlock()
		return err
	}
	cause := operationCause(ctx, causeOperatorTabSwitch)
	b.logNativeVisibility(old, oldID, "switch.hide", cause, false)
	if err := b.applyTabPresentation(target.Handle, rect, occlusions, visible); err != nil {
		_ = host.Show(old, visible)
		b.logNativeVisibility(old, oldID, "switch.rollback", causeRestore, visible)
		b.presentationMu.Unlock()
		return err
	}
	// Focus is secondary; publish the actual tab switch even if native focus is
	// rejected, with the separate focus receipt carrying detail.
	_ = b.focusNativeTab(ctx, host, target.Handle, target.ID, "human_tab_activation", visible)
	b.logNativeVisibility(target.Handle, target.ID, "switch.show", cause, visible)
	b.logNativeOcclusion(target.Handle, target.ID, "switch.show", len(occlusions), nil)
	b.mu.Lock()
	b.activeHandle, b.activeTabID = target.Handle, target.ID
	b.url, b.title, b.loading = target.URL, target.Title, target.Loading
	b.observation.NativeBrowserID = target.NativeBrowserID
	b.refreshNavFlagsLocked()
	b.mu.Unlock()
	b.presentationMu.Unlock()
	b.stopFindOnTabChange(old)
	b.postState()
	b.saveLibrary() // the active tab is part of the saved layout
	return nil
}

func (b *browserWiring) closeTab(ctx context.Context, tabID string) (*seam.BrowserNavigationReceipt, error) {
	b.presentationMu.Lock()
	b.mu.Lock()
	var target *browserTabState
	for _, tab := range b.tabs {
		if tab.ID == tabID {
			target = tab
			break
		}
	}
	if target == nil {
		b.mu.Unlock()
		b.presentationMu.Unlock()
		return nil, fmt.Errorf("browser tab not found")
	}
	if len(b.tabs) == 1 {
		binding, bound := browserTargetFromContext(ctx)
		if !bound || binding.handle != target.Handle || binding.targetID != b.targetID || binding.generation != b.generation {
			b.mu.Unlock()
			b.presentationMu.Unlock()
			return nil, fmt.Errorf("browser target changed before final-tab Home navigation")
		}
		snapshot := *target
		b.mu.Unlock()
		// The last tab is never destroyed. Navigate its existing native child to
		// the fixed local Home document. The page being closed is recorded for reopen
		// and the child that stays gets a new tab identity (recordLastTabClosed).
		// The configurable toolbar Home action remains a separate command.
		b.closePopupsWithTab(target.Handle, tabID, "final_tab_home")
		r := b.issueNavigation(withNavigationCause(tools.WithOrigin(ctx, b.toolbarOrigin), "final_tab_home"), bridge.BrowserActionNavigate, localBrowserHomeURL)
		b.presentationMu.Unlock()
		if r.Outcome == "issued" {
			b.recordLastTabClosed(snapshot.Handle, snapshot, tabID)
			b.postState()
			b.saveLibrary()
		}
		b.log.Info("browser final tab Home navigation", "module", string(seam.ModuleBrowser), "receipt", true,
			"tab_id", tabID, "operation_id", r.OperationID, "outcome", r.Outcome, "error_code", r.ErrorCode)
		return &r, nil
	}
	if target.Pinned {
		b.mu.Unlock()
		b.presentationMu.Unlock()
		return nil, fmt.Errorf("pinned browser tab must be unpinned before close")
	}
	wasActive := target.Handle == b.activeHandle
	host := b.adapter.host
	b.mu.Unlock()
	b.log.Info("browser tab close requested", "module", string(seam.ModuleBrowser), "receipt", true,
		"tab_id", target.ID, "native_handle", target.Handle, "was_active", wasActive)
	if err := host.Close(ctx, target.Handle); err != nil {
		b.presentationMu.Unlock()
		b.log.Warn("browser tab close failed", "module", string(seam.ModuleBrowser), "receipt", true,
			"tab_id", target.ID, "native_handle", target.Handle, "effect", "close_not_observed", "error", err)
		return nil, err
	}
	// Host.Close has observed BeforeClose, but fan-out may not have reached it.
	// The callback and this path share one idempotent state transition.
	reconciled, presentationErr := b.reconcileClosedTabLocked(target.Handle, "close_ack")
	b.presentationMu.Unlock()
	if reconciled {
		b.postState()
		b.saveLibrary()
		b.restoreFinalTabIfNone(target.Handle, "close_ack")
	}
	if presentationErr != nil {
		return nil, presentationErr
	}
	b.log.Info("browser tab close observed", "module", string(seam.ModuleBrowser), "receipt", true,
		"tab_id", target.ID, "native_handle", target.Handle, "was_active", wasActive, "reconciled", reconciled)
	return nil, nil
}
func (b *browserWiring) toggleBookmark() error {
	if b.libraryStore == nil {
		return fmt.Errorf("browser library store unavailable")
	}
	b.mu.Lock()
	tab := b.activeTabLocked()
	if tab == nil || tab.URL == "" || tab.URL == "about:blank" {
		b.mu.Unlock()
		return fmt.Errorf("no bookmarkable observed page")
	}
	if b.refuseSecureStore(context.Background(), "bookmark", tab) {
		b.mu.Unlock()
		return fmt.Errorf("%s: a secure tab can't be bookmarked", causeSecureStoreRefused)
	}
	url, title := tab.URL, tab.Title
	b.mu.Unlock()
	// The Palace write is the toggle; b.bookmarks only mirrors its result.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	mark, added, err := b.libraryStore.ToggleBookmark(ctx, url, title)
	if err != nil {
		b.log.Warn("browser bookmark toggle failed", "module", string(seam.ModuleBrowser), "receipt", true, "error", err.Error())
		return err
	}
	b.mu.Lock()
	kept := b.bookmarks[:0]
	for _, m := range b.bookmarks {
		if m.URL != mark.URL {
			kept = append(kept, m)
		}
	}
	b.bookmarks = kept
	if added {
		b.bookmarks = append(b.bookmarks, mark)
	}
	b.mu.Unlock()
	b.log.Info("browser bookmark toggled", "module", string(seam.ModuleBrowser), "receipt", true, "bookmark_id", mark.ID, "added", added)
	b.postState()
	return nil
}
func (b *browserWiring) setTabPinned(tabID string, pinned bool) error {
	b.mu.Lock()
	for _, tab := range b.tabs {
		if tab.ID == tabID {
			tab.Pinned = pinned
			b.pinnedFirstLocked()
			b.mu.Unlock()
			b.log.Info("browser tab pin changed", "module", string(seam.ModuleBrowser), "tab_id", tabID, "pinned", pinned)
			b.postState()
			b.saveLibrary()
			return nil
		}
	}
	b.mu.Unlock()
	return fmt.Errorf("browser tab not found")
}

// moveTab puts the tab at toIndex in the strip order; tabOrder is the one
// authority and the saved layout follows it.
func (b *browserWiring) moveTab(tabID string, toIndex int) error {
	b.mu.Lock()
	from := -1
	for i, handle := range b.tabOrder {
		if tab := b.tabs[handle]; tab != nil && tab.ID == tabID {
			from = i
			break
		}
	}
	if from < 0 {
		b.mu.Unlock()
		return fmt.Errorf("browser tab not found")
	}
	if toIndex < 0 || toIndex >= len(b.tabOrder) {
		n := len(b.tabOrder)
		b.mu.Unlock()
		return fmt.Errorf("tab position %d is outside the %d open tabs", toIndex, n)
	}
	if from == toIndex {
		b.mu.Unlock()
		return nil
	}
	handle := b.tabOrder[from]
	b.tabOrder = append(b.tabOrder[:from], b.tabOrder[from+1:]...)
	b.tabOrder = append(b.tabOrder, 0)
	copy(b.tabOrder[toIndex+1:], b.tabOrder[toIndex:])
	b.tabOrder[toIndex] = handle
	b.pinnedFirstLocked() // a tab cannot cross the pinned/unpinned boundary
	b.mu.Unlock()
	b.log.Info("browser tab moved", "module", string(seam.ModuleBrowser), "tab_id", tabID, "from", from, "to", toIndex)
	b.postState()
	b.saveLibrary()
	return nil
}

// moveTabBy moves a tab one place left (-1) or right (+1), never past the ends.
func (b *browserWiring) moveTabBy(tabID string, delta int) error {
	b.mu.Lock()
	at := -1
	for i, handle := range b.tabOrder {
		if tab := b.tabs[handle]; tab != nil && tab.ID == tabID {
			at = i
		}
	}
	n := len(b.tabOrder)
	b.mu.Unlock()
	if at < 0 {
		return fmt.Errorf("browser tab not found")
	}
	if at+delta < 0 || at+delta >= n {
		return nil
	}
	return b.moveTab(tabID, at+delta)
}
func (b *browserWiring) reopenClosedTab(ctx context.Context) error {
	b.mu.Lock()
	if len(b.closedTabs) == 0 {
		b.mu.Unlock()
		return fmt.Errorf("no closed browser tab")
	}
	closed := b.closedTabs[0]
	b.closedTabs = b.closedTabs[1:]
	b.mu.Unlock()
	url, basis, skipped := closed.replayTarget(b.configuredHomepage())
	if skipped != "" {
		b.log.Info("browser closed tab reopen url chosen", "module", string(seam.ModuleBrowser), "receipt", true,
			"tab_id", closed.ID, "restore_basis", basis, "skipped_cause", skipped, "navigation_url", secureLogURL(closed.Secure, url))
	}
	if b.reuseUntouchedHome(ctx, closed, url) {
		return nil
	}
	tabID, err := b.createTabWith(ctx, url, closed.Pinned, tabCreateOptions{secure: closed.Secure})
	b.log.Info("browser closed tab reopened", "module", string(seam.ModuleBrowser), "receipt", true,
		"closed_tab_id", closed.ID, "reopen_as", "new_tab", "error", err)
	if err != nil {
		b.returnClosedTab(closed)
		return err
	}
	if closed.reopenSlot > 0 {
		b.restoreTabSlot(tabID, closed.reopenSlot-1)
	}
	return nil
}
