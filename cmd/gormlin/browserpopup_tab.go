package main

import (
	"context"
	"fmt"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const popupTabTimeout = 20 * time.Second

// adoptPopupTab registers a tab-disposition popup CEF created at the stage, opener
// kept, as a tab. It runs on the fan-out so the tab exists before its own events.
func (b *browserWiring) adoptPopupTab(ev cef.Event) {
	p := ev.Popup
	background := p.Disposition == cef.DispositionNewBackgroundTab
	tabID := string(seam.NewOpaqueID())
	url := p.URL
	if url == "" {
		url = "about:blank"
	}
	b.mu.Lock()
	stopping, duplicate := b.shuttingDown || b.adapter == nil, b.tabs[ev.Handle] != nil
	// CEF creates a popup in its opener's profile: a secure tab's popup is secure.
	opener := b.tabs[p.OpenerHandle]
	secure := opener != nil && opener.Secure
	args := []any{"module", string(seam.ModuleBrowser), "receipt", true, "route", "tab_adopted",
		"disposition", cef.DispositionName(p.Disposition), "background", background, "tab_id", tabID,
		"native_handle", ev.Handle, "popup_browser_id", p.BrowserID, "opener_handle", p.OpenerHandle,
		"matched_by", p.MatchedBy, "secure", secure, "target_url", secureLogURL(secure, p.URL)}
	if opener != nil {
		args = append(args, "opener_tab_id", opener.ID)
	}
	if !stopping && !duplicate {
		b.tabs[ev.Handle] = &browserTabState{ID: tabID, Handle: ev.Handle, URL: url, Title: "New tab",
			Loading: true, NativeBrowserID: int(p.BrowserID), openerHandle: p.OpenerHandle, Secure: secure}
		b.insertAdoptedTabLocked(ev.Handle, p.OpenerHandle)
	}
	b.mu.Unlock()
	switch {
	case stopping || b.browserWindowTearingDown():
		b.log.Info("browser popup tab adoption refused", append(args, "reason", "browser_shutting_down",
			"effect", "host_shutdown_closes_it")...)
		return
	case duplicate:
		b.log.Warn("browser popup tab adoption refused", append(args, "effect", "popup_tab_not_adopted", "reason", "handle_already_a_tab")...)
		return
	}
	b.log.Info("browser popup tab registered", args...)
	if secure {
		b.logSecureTabCreated(tabID, ev.Handle, causePagePopupTab)
	}
	b.postState()
	go b.presentAdoptedTab(ev.Handle, tabID, background, secure, args)
}

// insertAdoptedTabLocked puts the tab right of its opener and the opener's
// earlier page-opened tabs, as Chrome does. Caller holds b.mu.
func (b *browserWiring) insertAdoptedTabLocked(handle, opener cef.Handle) {
	at := len(b.tabOrder)
	for i, candidate := range b.tabOrder {
		if candidate != opener {
			continue
		}
		for at = i + 1; at < len(b.tabOrder); at++ {
			if tab := b.tabs[b.tabOrder[at]]; tab == nil || tab.openerHandle != opener {
				break
			}
		}
		break
	}
	b.tabOrder = append(b.tabOrder, 0)
	copy(b.tabOrder[at+1:], b.tabOrder[at:])
	b.tabOrder[at] = handle
	b.pinnedFirstLocked()
}

// presentAdoptedTab gives the adopted child the owner, geometry and visibility
// of any tab; a foreground tab becomes active and takes focus like a new tab.
func (b *browserWiring) presentAdoptedTab(handle cef.Handle, tabID string, background, secure bool, args []any) {
	ctx, cancel := context.WithTimeout(context.Background(), popupTabTimeout)
	defer cancel()
	b.presentationMu.Lock()
	b.mu.Lock()
	host, rect, visible := b.adapter.host, b.stageRect, b.stageVisible
	occlusions := cloneStageOcclusions(b.stageOcclusions)
	old, oldID := b.activeHandle, b.activeTabID
	_, live := b.tabs[handle]
	b.mu.Unlock()
	if !live {
		b.presentationMu.Unlock()
		b.log.Info("browser popup tab closed before presentation", args...)
		return
	}
	hidOld := false
	err := b.readyAdoptedTab(ctx, host, handle, tabID, background || !visible, secure)
	if err == nil && !background && old != 0 && old != handle {
		if err = host.Show(old, false); err == nil {
			hidOld = true
			b.logNativeVisibility(old, oldID, "adopt.previous_hide", causePagePopupTab, false)
		}
	}
	if err == nil {
		err = b.applyTabPresentation(handle, rect, occlusions, visible && !background)
	}
	if err != nil {
		b.dropAdoptedTab(ctx, host, handle, old, oldID, hidOld, visible)
		b.presentationMu.Unlock()
		b.log.Warn("browser popup tab adoption failed", append(args, "error", err, "effect", "tab_closed")...)
		b.postState()
		return
	}
	b.logNativeVisibility(handle, tabID, "adopt.present", causePagePopupTab, visible && !background)
	if !background {
		b.mu.Lock()
		if tab := b.tabs[handle]; tab != nil {
			b.activeHandle, b.activeTabID = handle, tabID
			b.url, b.title, b.loading = tab.URL, tab.Title, tab.Loading
			b.observation.NativeBrowserID = tab.NativeBrowserID
			if !b.attached { // the first tab after none remained
				b.attached, b.reason, b.stateError = true, "", ""
			}
			b.refreshNavFlagsLocked()
		}
		b.mu.Unlock()
		b.logNativeOcclusion(handle, tabID, "adopt.present", len(occlusions), nil)
		_ = b.focusNativeTab(ctx, host, handle, tabID, "page_tab_adopted", visible)
	}
	b.presentationMu.Unlock()
	if !background {
		b.stopFindOnTabChange(old)
	}
	b.postState()
	b.saveLibrary()
	b.log.Info("browser popup tab adopted", append(args, "activated", !background, "stage_visible", visible)...)
}

// readyAdoptedTab checks the child runs in its opener's profile (content, or
// secure for a secure opener) and gives it the current owner's label; CEF shows
// it, so one that stays out of sight is hidden first.
func (b *browserWiring) readyAdoptedTab(ctx context.Context, host *cef.Host, handle cef.Handle, tabID string, hideFirst, secure bool) error {
	if hideFirst {
		if err := host.Show(handle, false); err != nil {
			return err
		}
		b.logNativeVisibility(handle, tabID, "adopt.initial_hide", causePagePopupTab, false)
	}
	actual, err := host.ReadContext(handle)
	if err != nil {
		return err
	}
	expected := cef.ContentContext
	if secure {
		expected = cef.SecureContext
	}
	if actual.Context != expected || !actual.SameExpected || actual.SharesOtherStorage {
		return fmt.Errorf("browser popup tab context isolation failed: expected=%s context=%s same_expected=%t shares_other_storage=%t",
			expected, actual.Context, actual.SameExpected, actual.SharesOtherStorage)
	}
	return b.inheritPageOwner(ctx, handle, tabID, causePagePopupTab)
}

// dropAdoptedTab unregisters a tab that could not be presented, closes its child
// and restores the previous tab. Caller holds presentationMu.
func (b *browserWiring) dropAdoptedTab(ctx context.Context, host *cef.Host, handle, old cef.Handle, oldID string, hidOld, visible bool) {
	b.mu.Lock()
	secure := b.tabs[handle] != nil && b.tabs[handle].Secure
	delete(b.tabs, handle)
	for i, candidate := range b.tabOrder {
		if candidate == handle {
			b.tabOrder = append(b.tabOrder[:i], b.tabOrder[i+1:]...)
			break
		}
	}
	b.mu.Unlock()
	if secure {
		b.secureTabRemoved("secure_popup_tab_dropped")
	}
	closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := host.Close(closeCtx, handle); err != nil {
		b.log.Warn("browser popup tab cleanup close failed", "effect", "popup_browser_may_stay_open", "module", string(seam.ModuleBrowser),
			"receipt", true, "native_handle", handle, "error", err)
	}
	if hidOld {
		if err := host.Show(old, visible); err != nil {
			b.log.Warn("browser popup tab restore failed", "effect", "previous_tab_may_stay_hidden", "module", string(seam.ModuleBrowser),
				"receipt", true, "native_handle", old, "error", err)
		}
		b.logNativeVisibility(old, oldID, "adopt.restore_previous", causeRestore, visible)
	}
}
