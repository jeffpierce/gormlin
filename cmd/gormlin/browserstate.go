package main

import (
	"fmt"
	"strings"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/shell"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

func (b *browserWiring) routeEvent(ev cef.Event) {
	if b.adapter != nil && b.browserWindowTearingDown() {
		return
	}
	if ev.Kind == cef.EventConsole {
		return
	}
	if ev.Kind == cef.EventKeyboard {
		b.routeKeyboardShortcut(ev)
		return
	}
	if ev.Kind == cef.EventDownload {
		b.observeDownload(ev)
		return
	}
	if ev.Kind == cef.EventFindResult {
		b.observeFindResult(ev)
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
		tab.URL = ev.Address
		tab.LoadError = ""
		if ev.Handle == b.activeHandle {
			b.url = ev.Address
			b.stateError = ""
		}
		historyReason, historyEntryID, historyRequestID := "", "", uint64(0)
		if ev.Handle == b.activeHandle {
			historyReason, historyEntryID, historyRequestID = b.recordHistoryAddressLocked(tab, ev.Address)
		}
		b.mu.Unlock()
		if historyReason != "" {
			b.log.Info("browser history address observed", "module", string(seam.ModuleBrowser),
				"receipt", true, "reason", historyReason, "entry_id", historyEntryID,
				"native_request_id", historyRequestID, "target_url", shell.RedactNavigationURL(ev.Address))
		}
		b.postState()
	case cef.EventLoadStart:
		b.mu.Lock()
		tab.LoadError = ""
		if ev.Handle == b.activeHandle {
			b.stateError = ""
		}
		b.mu.Unlock()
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
		b.postState()
	case cef.EventLoadError:
		b.mu.Lock()
		tab.LoadError = boundedBrowserCause(ev.LoadError.URL, ev.LoadError.Code)
		b.mu.Unlock()
		b.postState()
	case cef.EventTitle:
		b.mu.Lock()
		tab.Title = ev.Title
		if ev.Handle == b.activeHandle {
			b.title = ev.Title
			b.updateHistoryTitleLocked(tab, ev.Title)
		}
		b.mu.Unlock()
		b.postState()
	}
	if ev.Kind == cef.EventAddress || ev.Kind == cef.EventTitle {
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

func hostEventKind(k cef.EventKind) string {
	switch k {
	case cef.EventTitle:
		return browsertools.HostEventTitle
	case cef.EventAddress:
		return browsertools.HostEventAddress
	case cef.EventConsole:
		return browsertools.HostEventConsole
	case cef.EventCreated:
		return browsertools.HostEventCreated
	case cef.EventBeforeClose:
		return browsertools.HostEventBeforeClose
	case cef.EventLoadEnd:
		return browsertools.HostEventLoadEnd
	case cef.EventLoadError:
		return browsertools.HostEventLoadError
	case cef.EventLoadStart:
		return browsertools.HostEventLoadStart
	default:
		return "UNKNOWN"
	}
}

func (b *browserWiring) postState() {
	if b.router == nil {
		return
	}
	if b.browserWindowTearingDown() {
		return
	}
	owner := b.ownerSnapshot()
	b.mu.Lock()
	if b.observationChanged != nil {
		close(b.observationChanged)
	}
	b.observationChanged = make(chan struct{})
	state := map[string]any{
		"input_owner": owner,
		"attached":    b.attached, "target_id": b.targetID, "generation": b.generation,
		"url": b.url, "title": b.title, "loading": b.loading,
		"can_go_back": b.canGoBack, "can_go_forward": b.canGoForward,
		"observation": b.observationLocked(), "navigation": b.lastNavigation,
		"keyboard_shortcut": b.lastKeyboard,
		"downloads":         b.chrome.downloadsCopy(),
		"find":              b.chrome.findCopy(),
		"source_progress":   b.sourceProgressLocked(),
		"tabs":              b.tabSnapshotsLocked(), "active_tab_id": b.activeTabID,
		"history_status": b.historyStatus,
		"history":        append([]seam.BrowserHistoryEntry(nil), b.history...),
		"bookmarks":      append([]seam.BrowserBookmark(nil), b.bookmarks...),
		"answers":        append([]seam.BrowserAnswerReference(nil), b.answers...),
	}
	stateError := b.stateError
	if stateError == "" {
		if tab := b.activeTabLocked(); tab != nil {
			stateError = tab.LoadError
		}
	}
	if stateError != "" {
		state["error"] = stateError
	}
	if !b.attached && b.reason != "" {
		state["reason"] = b.reason
	}
	b.mu.Unlock()
	if err := b.router.PostBrowserState(state); err != nil {
		if b.browserWindowTearingDown() {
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

func boundedBrowserCause(failedURL string, code int64) string {
	value := fmt.Sprintf("load failed (%d)", code)
	if code == -3 {
		value = "load cancelled (-3)"
	}
	if failedURL != "" {
		value += ": " + failedURL
	}
	value = strings.TrimSpace(value)
	if len(value) > 256 {
		value = value[:256]
	}
	return value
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
