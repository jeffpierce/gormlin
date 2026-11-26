package main

import (
	"context"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

const causeExtensionWindow = "extension_window"

func (b *browserWiring) openExtensionWindow(ctx context.Context, host *cef.Host, address string) (string, error) {
	b.mu.Lock()
	available := b.adapter != nil && b.adapter.host == host && b.attached &&
		b.stageVisible && !b.workClosing && !b.shuttingDown
	b.mu.Unlock()
	if !available {
		return "", cef.ErrExtensionShellUnavailable
	}

	target := b.newTabURL(address, causeExtensionWindow, true)
	tabID, err := b.createTabWith(ctx, target, false, tabCreateOptions{cause: causeExtensionWindow})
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
		committed := selected && (tab.initialReplayObserved || target == "about:blank")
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
