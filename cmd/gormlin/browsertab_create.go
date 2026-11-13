package main

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// tabCreateOptions declare a tab no operator or agent command asked for.
type tabCreateOptions struct {
	cause      string // visibility cause in receipts; empty: operator or agent new tab
	background bool   // NEW_BACKGROUND_TAB: loads hidden and the active tab stays
	pageOwner  bool   // no operation context: the tab takes the current owner's label
	secure     bool   // create the tab in the secure (in-memory) profile; fixed for its life
}

func (b *browserWiring) createTab(ctx context.Context, url string, pinned bool) (string, error) {
	return b.createTabWith(ctx, url, pinned, tabCreateOptions{})
}

// createTabWith registers a blank native child before asking CEF to navigate
// it. CreateBrowser can deliver URL/load callbacks synchronously; issuing the
// requested URL in CreateBrowser therefore races tab registration and loses
// the entire observation sequence.
func (b *browserWiring) createTabWith(ctx context.Context, url string, pinned bool, opts tabCreateOptions) (createdID string, createErr error) {
	if opts.secure {
		// The tab joins the live secure session or starts one, whose sealed
		// cookies are in the profile before its first request.
		b.secure.sessionMu.Lock()
		defer b.secure.sessionMu.Unlock()
		if err := b.beginSecureSessionLocked(ctx); err != nil {
			return "", err // no session started, so none is ended
		}
		defer func() { // runs before the unlock; the session end waits for it
			if createErr != nil {
				b.secureTabRemoved("secure_tab_create_failed")
			}
		}()
	}
	b.presentationMu.Lock()
	b.mu.Lock()
	if binding, bound := browserTargetFromContext(ctx); bound && (binding.handle != b.activeHandle || binding.targetID != b.targetID || binding.generation != b.generation) {
		b.mu.Unlock()
		b.presentationMu.Unlock()
		return "", fmt.Errorf("browser target changed before tab creation")
	}
	host, rect, visible, occlusions := b.adapter.host, b.stageRect, b.stageVisible, cloneStageOcclusions(b.stageOcclusions)
	old, oldID := b.activeHandle, b.activeTabID
	oldURL, oldTitle, oldLoading, oldNativeID := b.url, b.title, b.loading, b.observation.NativeBrowserID
	oldAttached, oldReason, oldStateError := b.attached, b.reason, b.stateError
	b.mu.Unlock()
	cause := opts.cause
	if cause == "" {
		cause = operationCause(ctx, causeOperatorNewTab)
	}
	renderer, source, resolveErr := b.resolveRendererRect(ctx, host, rect)
	if resolveErr != nil {
		b.presentationMu.Unlock()
		return "", resolveErr
	}
	b.rememberRendererRect(renderer, source)

	create := host.CreateBrowser
	if opts.secure {
		create = host.CreateSecureBrowser
	}
	handle, err := create("about:blank", renderer)
	if err != nil {
		b.presentationMu.Unlock()
		return "", err
	}
	tabID := string(seam.NewOpaqueID())
	registered := false
	cleanup := func(cause error) (string, error) {
		var closeErr, restoreErr error
		if registered {
			b.mu.Lock()
			delete(b.tabs, handle)
			for i, candidate := range b.tabOrder {
				if candidate == handle {
					b.tabOrder = append(b.tabOrder[:i], b.tabOrder[i+1:]...)
					break
				}
			}
			if b.activeHandle == handle {
				b.activeHandle, b.activeTabID = old, oldID
				b.attached, b.reason, b.stateError = oldAttached, oldReason, oldStateError
				if previous := b.tabs[old]; previous != nil {
					b.url, b.title, b.loading = previous.URL, previous.Title, previous.Loading
					b.observation.NativeBrowserID = previous.NativeBrowserID
					b.refreshNavFlagsLocked()
				} else {
					b.url, b.title, b.loading = oldURL, oldTitle, oldLoading
					b.observation.NativeBrowserID = oldNativeID
					b.canGoBack, b.canGoForward = false, false
				}
			}
			b.mu.Unlock()
		}
		// Creation owns this unfinished child. Cancellation must not prevent its
		// bounded cleanup and leave a native child outside the tab registry.
		cleanupCtx, cancelCleanup := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		closeErr = host.Close(cleanupCtx, handle)
		cancelCleanup()
		if old != 0 && !opts.background {
			restoreErr = host.Show(old, visible)
			b.logNativeVisibility(old, oldID, "create.restore_previous", causeRestore, visible)
		}
		b.presentationMu.Unlock()
		if closeErr != nil {
			b.log.Warn("browser tab create cleanup close failed", "effect", "stray_browser_view_may_remain", "module", string(seam.ModuleBrowser),
				"receipt", true, "handle", handle, "error", closeErr)
		}
		if restoreErr != nil {
			b.log.Warn("browser tab create restore failed", "effect", "previous_tab_may_stay_hidden", "module", string(seam.ModuleBrowser),
				"receipt", true, "handle", old, "error", restoreErr)
		}
		b.postState()
		b.saveLibrary()
		return "", cause
	}

	// Register before the requested navigation. Blank-load callbacks may have
	// preceded this point, but none of them describe the requested document.
	b.mu.Lock()
	b.tabs[handle] = &browserTabState{ID: tabID, Handle: handle, URL: "about:blank", Title: "New tab", Pinned: pinned, Secure: opts.secure}
	b.tabOrder = append(b.tabOrder, handle)
	b.pinnedFirstLocked()
	if !opts.background {
		b.activeHandle, b.activeTabID = handle, tabID
		b.url, b.title, b.loading = "about:blank", "New tab", false
		b.observation.NativeBrowserID = 0
		if !b.attached { // the first tab after none remained
			b.attached, b.reason, b.stateError = true, "", ""
		}
	}
	b.mu.Unlock()
	registered = true

	// CEF creates the child visible. Keep both children hidden while the new
	// tab is registered and its requested navigation is admitted.
	if err = host.Show(handle, false); err != nil {
		return cleanup(err)
	}
	b.logNativeVisibility(handle, tabID, "create.initial_hide", cause, false)
	if opts.pageOwner {
		err = b.inheritPageOwner(ctx, handle, tabID, cause)
	} else {
		err = b.inheritTabOwner(ctx, handle, tabID)
	}
	if err != nil {
		return cleanup(err)
	}
	if old != 0 && !opts.background {
		if err = host.Show(old, false); err != nil {
			return cleanup(err)
		}
		b.logNativeVisibility(old, oldID, "create.previous_hide", cause, false)
	}
	if err = b.applyTabPresentation(handle, rect, occlusions, false); err != nil {
		return cleanup(err)
	}

	b.mu.Lock()
	if tab := b.tabs[handle]; tab != nil {
		tab.URL, tab.Loading = url, url != "about:blank"
		if b.activeHandle == handle {
			b.url, b.title, b.loading = tab.URL, tab.Title, tab.Loading
		}
	}
	b.mu.Unlock()
	if url != "about:blank" {
		if err = host.NavigateContext(ctx, handle, url); err != nil {
			return cleanup(err)
		}
	}
	if !opts.background {
		if err = b.applyTabPresentation(handle, rect, occlusions, visible); err != nil {
			return cleanup(err)
		}
		b.logNativeVisibility(handle, tabID, "create.show", cause, visible)
		b.logNativeOcclusion(handle, tabID, "create.show", len(occlusions), nil)
		b.logRendererRect(ctx, handle, "create", source, rect, renderer, visible)
		_ = b.focusNativeTab(ctx, host, handle, tabID, "visible_tab_created", visible)
	}
	b.presentationMu.Unlock()
	if opts.secure {
		b.logSecureTabCreated(tabID, handle, cause)
		b.ensureSecureSaveLoop()
	}
	b.postState()
	b.saveLibrary()
	return tabID, nil
}
