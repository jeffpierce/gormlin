package main

import (
	"context"
	"fmt"
	"net/url"
	"sync/atomic"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/neterr"
)

const causeExtensionWindow = "extension_window"

func (b *browserWiring) openExtensionWindow(ctx context.Context, host *cef.Host, address string, private bool) (tabID string, err error) {
	var attempts atomic.Int32
	defer func() {
		if err != nil {
			err = &cef.ExtensionWindowOpenError{Cause: err, PresentationAttempts: int(attempts.Load())}
		}
	}()
	b.mu.Lock()
	available := b.adapter != nil && b.adapter.host == host && (private || (b.attached && b.stageVisible)) &&
		!b.workClosing && !b.shuttingDown
	b.mu.Unlock()
	if !available {
		return "", cef.ErrExtensionShellUnavailable
	}

	target := address
	if target == "" && private {
		target = privateBrowserHomeURL
	} else if target == "" {
		target = b.newTabURL(address, causeExtensionWindow, true)
	}
	tabID, err = b.createTabWith(ctx, target, false, tabCreateOptions{
		cause: causeExtensionWindow, private: private, presentationAttempts: &attempts,
	})
	if err != nil {
		return tabID, err
	}
	// Wait for the address fan-out to observe the replacement document.
	// Native navigation acceptance alone can still lead to a load error.
	poll := time.NewTicker(40 * time.Millisecond)
	defer poll.Stop()
	for {
		b.mu.Lock()
		tab := b.tabByIDLocked(tabID)
		selected := b.activeTabID == tabID
		accept := tab != nil && tab.creation != nil && tab.creation.navigationAccepted &&
			!b.workClosing && !b.shuttingDown
		if accept && !private {
			accept = selected && b.attached && b.stageVisible
		}
		var failed error
		var owner *browserPopupAdoption
		committed := false
		if tab != nil {
			owner = tab.adoption
			if tab.loadErrorCode != 0 {
				failed = fmt.Errorf("%w: replacement load failed: %s", cef.ErrExtensionTabNotShown, neterr.Text(int(tab.loadErrorCode)))
			} else if tab.LoadError != "" || tab.initialReplayCanceled {
				failed = cef.ErrExtensionTabNotShown
			}
			// The creation driver already settled adoption presentation. For
			// private tabs, a later operator selection can have its own pending
			// presentation while the committed replacement remains in the strip.
			committed = accept && (tab.initialReplayObserved || target == "about:blank") && extensionTargetCommitted(tab.URL, target)
		}
		b.mu.Unlock()
		if !accept && failed == nil {
			failed = cef.ErrExtensionTabNotShown
		}
		if failed == nil && committed && owner != nil && b.popupAdoptionLive(owner) {
			return tabID, nil
		}
		if failed == nil {
			select {
			case <-ctx.Done():
				failed = ctx.Err()
			case <-poll.C:
				continue
			}
		}
		if private && owner != nil {
			b.failPopupAdoption(owner, failed)
		}
		return tabID, failed
	}
}

func (b *browserWiring) postPrivateExtensionWindowOutcome(failed bool) {
	b.mu.Lock()
	b.privateExtensionNotice = ""
	if failed {
		b.privateExtensionNotice = "Could not open the extension’s private tab. Try again."
	}
	b.mu.Unlock()
	b.postState()
}

func extensionTargetCommitted(observed, target string) bool {
	if observed == target {
		return true
	}
	// A configured Home can omit the origin's slash, which Chromium inserts
	// on commit. Comparing a path with and without its slash would also allow
	// redirects to a different document, so only normalize origin paths.
	u, err := url.Parse(target)
	if err != nil || u.Host == "" || u.Path != "" {
		return false
	}
	u.Path = "/"
	return observed == u.String()
}
