package main

import (
	"strings"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

func (b *browserWiring) routeEvent(ev cef.Event) {
	if b.adapter != nil && b.browserWindowRetiring() { // a quit asking the pages still routes them
		return
	}
	if ev.Kind == cef.EventConsole {
		return
	}
	if b.routeChromeEvent(ev) {
		return
	}
	if ev.Kind == cef.EventNativeNavigation {
		b.observeNativeNavigation(ev)
		return
	}
	if ev.Kind == cef.EventOpenLinkTab {
		b.openContextLinkTab(ev)
		return
	}
	if ev.Kind == cef.EventContextViewSource || ev.Kind == cef.EventContextSearchSelection {
		b.openContextMenuItemTab(ev)
		return
	}
	if ev.Kind == cef.EventSecureRefusal {
		b.observeSecureRefusal(ev)
		return
	}
	if ev.Kind >= cef.EventContextCopyImage && ev.Kind <= cef.EventContextClipboardResult {
		b.routeContextMenuEvent(ev)
		return
	}
	if b.adapter == nil {
		return
	}
	if ev.Kind == cef.EventBeforeClose {
		b.routeBeforeClose(ev)
		return
	}
	b.mu.Lock()
	tab := b.tabs[ev.Handle]
	if tab == nil {
		b.mu.Unlock()
		return
	}
	b.observation.Revision++
	b.observation.ObservedAt = time.Now().UTC()
	b.mu.Unlock()
	switch ev.Kind {
	case cef.EventCreated:
		b.mu.Lock()
		if ev.Handle == b.activeHandle {
			b.attached = true
			b.observation.NativeBrowserID = int(ev.NativeBrowserID)
		}
		tab.NativeBrowserID = int(ev.NativeBrowserID)
		b.mu.Unlock()
		b.postState()
	case cef.EventAddress:
		b.mu.Lock()
		b.forgetFaviconOnOriginChangeLocked(tab, ev.Address)
		tab.URL = ev.Address
		tab.noteAddressReplayable(ev.Address, ev.PostReached)
		if tab.untouchedHome && strings.TrimSuffix(ev.Address, "/") != strings.TrimSuffix(localBrowserHomeURL, "/") {
			tab.untouchedHome = false // the replacement Home was used
		}
		tab.LoadError, tab.loadErrorCode = "", 0
		if ev.Handle == b.activeHandle {
			b.url = ev.Address
			b.stateError = ""
		}
		historyReason, historyEntryID, historyRequestID := "", "", uint64(0)
		if ev.Handle == b.activeHandle {
			historyReason, historyEntryID, historyRequestID = b.recordHistoryAddressLocked(tab, ev.Address)
		}
		markURL, markEpoch, readMark := b.claimBookmarkReadLocked(tab)
		b.mu.Unlock()
		go b.refreshTabZoom(ev.Handle, "navigation_commit")
		if readMark {
			go b.readTabBookmark(ev.Handle, markURL, markEpoch, "navigation_commit")
		}
		if historyReason != "" {
			b.log.Info("browser history address observed", "module", string(seam.ModuleBrowser),
				"receipt", true, "reason", historyReason, "entry_id", historyEntryID,
				"native_request_id", historyRequestID, "target_url", secureLogURL(tab.Secure, ev.Address))
		}
		b.postState()
	case cef.EventLoadStart:
		b.mu.Lock()
		tab.LoadError, tab.loadErrorCode = "", 0
		if ev.Handle == b.activeHandle {
			b.stateError = ""
		}
		b.mu.Unlock()
		b.withdrawAppLinkPrompts(ev.Handle, "page_navigated")
		b.postState()
	case cef.EventLoadingState:
		b.mu.Lock()
		if ev.Handle == b.activeHandle {
			b.loading = ev.LoadingState.Loading
		}
		tab.Loading = ev.LoadingState.Loading
		if ev.Handle == b.activeHandle {
			b.canGoBack = ev.LoadingState.CanGoBack
			b.canGoForward = ev.LoadingState.CanGoForward
		}
		b.mu.Unlock()
		b.postState()
	case cef.EventLoadEnd:
		b.mu.Lock()
		b.mu.Unlock()
		go b.refreshTabZoom(ev.Handle, "load_end")
		b.postState()
	case cef.EventLoadError:
		b.mu.Lock()
		report := b.applyLoadErrorLocked(tab, ev)
		b.mu.Unlock()
		b.logLoadError(ev, report)
		b.postState()
	case cef.EventTitle:
		b.mu.Lock()
		kept := b.observeTitleLocked(tab, ev)
		b.mu.Unlock()
		b.logHistoryTitleKept(kept)
		b.postState()
	}
	if ev.Kind == cef.EventAddress || ev.Kind == cef.EventTitle || ev.Kind == cef.EventLoadError {
		b.saveLibrary()
	}
	he := browsertools.HostEvent{Kind: hostEventKind(ev.Kind)}
	switch ev.Kind {
	case cef.EventTitle:
		he.Data = ev.Title
	case cef.EventAddress:
		he.Data = ev.Address
	case cef.EventLoadError:
		he.Data = ev.LoadError.URL
	}
	select {
	case b.adapter.events <- he:
	default:
		b.log.Debug("browser host event dropped (no waiter)", "module", string(seam.ModuleBrowser), "kind", he.Kind)
	}
}

func (b *browserWiring) postState() {
	if b.router == nil {
		return
	}
	if b.browserWindowRetiring() { // a quit asking the pages still shows their prompts
		return
	}
	owner := b.ownerSnapshot()
	b.mu.Lock()
	if b.observationChanged != nil {
		close(b.observationChanged)
	}
	b.observationChanged = make(chan struct{})
	if b.activeHandle != 0 && b.activeHandle != b.chrome.zoomSeenHandle {
		// Any tab activation path ends here: read the newly shown tab's zoom.
		b.chrome.zoomSeenHandle = b.activeHandle
		go b.refreshTabZoom(b.activeHandle, "tab_activated")
	}
	if markURL, markEpoch, readMark := b.claimBookmarkReadLocked(b.activeTabLocked()); readMark {
		// The active tab's star is read when its address is not known yet: a
		// restored tab, a tab never read, or the address of a failed load.
		go b.readTabBookmark(b.activeHandle, markURL, markEpoch, "active_tab_address_unread")
	}
	state := seam.BrowserStateEvent{
		InputOwner: owner,
		Attached:   b.attached, TargetID: b.targetID, Generation: b.generation,
		URL: b.url, Title: b.title, Loading: b.loading,
		CanGoBack: b.canGoBack, CanGoForward: b.canGoForward,
		Observation: b.observationLocked(), Navigation: b.lastNavigation,
		KeyboardShortcut: b.lastKeyboard,
		SourceProgress:   b.sourceProgressLocked(),
		Tabs:             b.tabSnapshotsLocked(), ActiveTabID: b.activeTabID,
		HistoryStatus:   b.historyStatus,
		History:         append([]seam.BrowserHistoryEntry(nil), b.history...),
		Bookmarks:       append([]seam.BrowserBookmark(nil), b.bookmarks...),
		Answers:         append([]seam.BrowserAnswerReference(nil), b.answers...),
		ExternalOpenSeq: b.externalOpenSeq,
	}
	b.addChromeState(&state)
	stateError := b.stateError
	if stateError == "" {
		if tab := b.activeTabLocked(); tab != nil {
			stateError = tab.LoadError
		}
	}
	if stateError != "" {
		state.Error = stateError
	}
	if !b.attached && b.reason != "" {
		state.Reason = b.reason
	}
	activeTab := b.activeTabLocked()
	secureActive := activeTab != nil && activeTab.Secure
	b.mu.Unlock()
	state.Secure = b.secureStatus()
	b.reconcileCaptureExclusion(secureActive)
	if err := b.router.PostBrowserState(state); err != nil {
		if b.browserWindowRetiring() {
			b.log.Info("browser state post superseded by shell close", "module", string(seam.ModuleBrowser),
				"receipt", true)
			return
		}
		b.log.Error("browser state post failed", "module", string(seam.ModuleBrowser), "error", err.Error())
	}
}

func (b *browserWiring) refreshNavFlagsLocked() {
	if b.adapter == nil {
		return
	}
	tab := b.activeTabLocked()
	if tab == nil {
		return
	}
	back, backErr := b.adapter.host.CanGoBack(tab.Handle)
	forward, forwardErr := b.adapter.host.CanGoForward(tab.Handle)
	if backErr == nil {
		b.canGoBack = back
	}
	if forwardErr == nil {
		b.canGoForward = forward
	}
}

func (b *browserWiring) RepostState() { b.postState() }

// recordHistoryAddressLocked is called only after an address callback has
// arrived. Native before-browse classifies the transition; this function
// retains every fresh native visit, including traversal and reload. URL
// equality is only a fallback for an address callback with no new native
// navigation identity, which fences duplicate engine notifications.
func (b *browserWiring) recordHistoryAddressLocked(tab *browserTabState, address string) (string, string, uint64) {
	if tab == nil {
		return "", "", 0
	}
	kind, requestID := tab.pendingHistoryKind, tab.pendingHistoryRequest
	hasNativeNavigation := tab.pendingHistoryNavigation
	tab.pendingHistoryKind, tab.pendingHistoryRequest, tab.pendingHistoryNavigation = "", 0, false
	if address == "" || address == "about:blank" {
		return "", "", requestID
	}
	if tab.Secure && b.secureIncognito() { // an incognito session keeps no history
		return "secure_incognito_not_recorded", "", requestID
	}
	if !hasNativeNavigation && tab.lastHistoryAddress == address {
		// An address callback without a fresh before-browse identity is a
		// duplicate notification. This fallback never suppresses a genuine
		// same-URL navigation, because those receive a new native signal.
		return "address_duplicate", tab.historyEntryID, requestID
	}
	entry := seam.BrowserHistoryEntry{ID: string(seam.NewOpaqueID()), URL: address, Title: tab.Title, ObservedAt: time.Now().UTC()}
	b.history = append(b.history, entry)
	tab.historyEntryID = entry.ID
	tab.lastHistoryAddress = address
	b.historyStatus.Revision++
	switch kind {
	case "traversal":
		kind = "traversal_visit"
	case "reload":
		kind = "reload_visit"
	case "":
		kind = "unclassified_visit"
	}
	return kind, entry.ID, requestID
}

func (b *browserWiring) updateHistoryTitleLocked(tab *browserTabState, title string) {
	if tab == nil || tab.historyEntryID == "" {
		return
	}
	for i := range b.history {
		if b.history[i].ID != tab.historyEntryID {
			continue
		}
		if b.history[i].Title != title {
			b.history[i].Title = title
			b.historyStatus.Revision++
		}
		return
	}
}
