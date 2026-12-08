package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func (b *browserWiring) advanceCreatedTab(op *browserTabCreation) error {
	a := op.adoption
	o, err := awaitRestoreCreation(context.Background(), op.creation)
	if err != nil {
		return err
	}
	if !o.Created || o.Closed || !o.Key.Valid() {
		return fmt.Errorf("tab creation has no confirmed live native child")
	}
	a.key = o.Key
	b.mu.Lock()
	if existing := b.tabs[o.Handle]; existing != nil && existing.Key != o.Key {
		b.mu.Unlock()
		a.host.CloseBrowser(context.Background(), o.Key, cef.CloseVisible)
		return fmt.Errorf("tab creation native handle already belongs to another child")
	}
	if a.host.BrowserClosed(o.Key) {
		b.mu.Unlock()
		return fmt.Errorf("created tab already retired")
	}
	tab := &browserTabState{ID: a.tabID, Handle: o.Handle, Key: o.Key, URL: "about:blank", Title: "New tab", Pinned: op.pinned, Secure: op.opts.secure, adoption: a, creation: op}
	execution := tools.ExecutionContextFrom(op.ctx)
	if execution.ToolCallID != "" {
		tab.siteAgentOperation = execution.OperationID
		tab.siteAgentID = string(execution.StandingAgentID)
		tab.siteAgentDone = execution.OperationDone
	}
	if op.opts.private {
		b.initializeCreatedPrivateTabLocked(tab, op.opts.privateOpener)
	}
	b.tabs[o.Handle] = tab
	b.tabOrder = append(b.tabOrder, o.Handle)
	b.pinnedFirstLocked()
	op.registered = true
	b.mu.Unlock()
	b.postState()
	// Every operation is retained on the same per-tab creation owner. No wait
	// holds the presentation lock, so close prompts and Retry remain usable.
	op.hide = a.host.ShowBrowser(op.ctx, a.key, false)
	if _, err = op.hide.Wait(context.Background()); err != nil {
		return err
	}
	if op.opts.pageOwner {
		err = b.inheritPageOwner(op.ctx, o.Handle, a.tabID, op.opts.cause)
	} else {
		err = b.inheritTabOwner(op.ctx, o.Handle, a.tabID)
	}
	if err != nil {
		return err
	}
	if op.url != "about:blank" {
		if execution.ToolCallID != "" {
			bypassCtx, cancel := context.WithTimeout(op.ctx, 3*time.Second)
			err = a.host.SetServiceWorkerBypass(bypassCtx, o.Handle, true)
			cancel()
			if err != nil {
				return fmt.Errorf("new agent tab site policy unavailable: %w", err)
			}
			if execution.OperationDone != nil {
				go b.restoreSiteWorkerAfterOperation(o.Handle, execution.OperationID, execution.OperationDone)
			}
		}
		op.navigate = a.host.NavigateBrowser(op.ctx, a.key, op.url, b.initialTabNavigationGuard(a.key))
		if _, err = op.navigate.Wait(context.Background()); err != nil {
			if errors.Is(err, errInitialTabIntentSuperseded) {
				return nil
			} // a newer explicit destination owns this live child
			return err
		}
	}
	b.mu.Lock()
	op.navigationAccepted = true
	b.mu.Unlock()
	b.acceptInitialTabNavigation(a.key, op.url)
	// Navigation acceptance is not a load-complete observation. The fanout
	// owns address/loading state; never overwrite a synchronous native event.
	if !op.opts.background && b.adoptionSelectionCurrent(a) {
		if op.opts.cause == causeExtensionWindow {
			err = b.presentPopupActivation(op.ctx, a, op.opts.presentationAttempts)
		} else {
			err = b.restoreSavedActivation(op.ctx, &a.activation)
		}
		if err != nil {
			return err
		}
		b.mu.Lock()
		current, visible := b.activeHandle == a.key.Handle() && b.attached, b.stageVisible
		b.mu.Unlock()
		if current {
			_ = b.focusNativeTab(op.ctx, a.host, a.key.Handle(), a.tabID, "visible_tab_created", visible)
		}
	}
	b.log.Info("browser tab create stages settled", "module", "browser", "receipt", true,
		"tab_id", a.tabID, "browser_key", a.key.String(), "secure", op.opts.secure, "background", op.opts.background,
		"navigation_completion", "not_confirmed")
	if op.opts.secure {
		b.logSecureTabCreated(a.tabID, o.Handle, op.opts.cause)
		b.ensureSecureSaveLoop()
	}
	b.saveLibrary()
	return nil
}
