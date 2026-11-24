package main

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func (b *browserWiring) stopSelectedBrowserLoad(ctx context.Context) bridge.BrowserControlResult {
	b.mu.Lock()
	binding := browserTargetBinding{handle: b.activeHandle, targetID: b.targetID, generation: b.generation}
	var key cef.BrowserKey
	if tab := b.tabs[binding.handle]; b.attached && b.adapter != nil && b.adapter.host != nil && tab != nil {
		key = tab.Key
	}
	b.mu.Unlock()

	result := bridge.BrowserControlResult{Action: bridge.BrowserActionStop, Outcome: seam.BrowserOutcomeAccepted}
	if key.Valid() {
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
	return result
}
