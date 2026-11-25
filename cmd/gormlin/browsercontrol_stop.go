package main

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// stopSelectedBrowserLoad stops the load of the tab showing now. Like every
// operator control it acts while an agent drives, and marks that agent.
func (b *browserWiring) stopSelectedBrowserLoad(ctx context.Context, cmd bridge.BrowserControlEvent) bridge.BrowserControlResult {
	owner := b.ownerSnapshot()
	b.mu.Lock()
	binding := browserTargetBinding{handle: b.activeHandle, targetID: b.targetID, generation: b.generation}
	tabID := b.activeTabID
	var key cef.BrowserKey
	if tab := b.tabs[binding.handle]; b.attached && b.adapter != nil && b.adapter.host != nil && tab != nil {
		key = tab.Key
	}
	b.mu.Unlock()

	result := bridge.BrowserControlResult{Action: bridge.BrowserActionStop, Outcome: seam.BrowserOutcomeAccepted}
	marked := seam.OpaqueID("")
	if key.Valid() {
		marked = b.operatorActed(bridge.BrowserActionStop, tabID)
		ctx = withBrowserTarget(tools.WithOrigin(ctx, b.toolbarOrigin), binding)
		nav := b.issueBrowserNavigation(ctx, bridge.BrowserActionStop, "", &key)
		result.Navigation = &nav
		result.Outcome, result.ErrorCode, result.Error = seam.BrowserControlOutcome(nav.Outcome), nav.ErrorCode, nav.Error
	} else {
		b.log.Info("browser stop found no page", "module", "browser", "receipt", true,
			"action", bridge.BrowserActionStop, "target_id", binding.targetID, "generation", binding.generation)
	}

	result.InputOwner = b.ownerSnapshot()
	b.mu.Lock()
	result.Attached, result.TargetID, result.Generation = b.attached, b.targetID, b.generation
	result.URL, result.Title, result.Loading = b.url, b.title, b.loading
	result.CanGoBack, result.CanGoForward = b.canGoBack, b.canGoForward
	result.Observation = b.observationLocked()
	b.populateLibraryLocked(&result)
	b.mu.Unlock()
	if key.Valid() {
		b.logControlActed(cmd, tabID, owner, marked, result)
	}
	return result
}
