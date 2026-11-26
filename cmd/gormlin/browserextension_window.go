package main

import (
	"context"
	"net/url"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

const causeExtensionWindow = "extension_window"

func (b *browserWiring) openExtensionWindow(ctx context.Context, host *cef.Host, address string, private bool) (string, error) {
	b.mu.Lock()
	available := b.adapter != nil && b.adapter.host == host && b.attached &&
		b.stageVisible && !b.workClosing && !b.shuttingDown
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
	tabID, err := b.createTabWith(ctx, target, false, tabCreateOptions{cause: causeExtensionWindow, private: private})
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
		selected := tab != nil && tab.creation != nil && tab.creation.navigationAccepted &&
			b.activeTabID == tabID && b.attached && b.stageVisible &&
			!b.workClosing && !b.shuttingDown
		failed := !selected || tab.LoadError != "" || tab.initialReplayCanceled
		committed := selected && (tab.initialReplayObserved || target == "about:blank") && extensionTargetCommitted(tab.URL, target)
		b.mu.Unlock()
		if failed {
			return tabID, cef.ErrExtensionTabNotShown
		}
		if committed {
			return tabID, nil
		}
		select {
		case <-ctx.Done():
			return tabID, ctx.Err()
		case <-poll.C:
		}
	}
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
