package main

import (
	"context"
	"errors"
)

// closeOwners stops every composed owner except the message authority, in the
// order used after actual native retirement for partial and full graphs. The policy
// park loop goes first because it writes through the message authority and the
// alerts store. The caller closes the message authority last: shutdown stops the
// shell in between.
func (n *windowNormal) closeOwners() error {
	var result error
	if n.remote != nil {
		result = errors.Join(result, n.remote.Close())
	}
	if n.remoteStateClose != nil {
		n.remoteStateClose()
	}
	// Keep Palace, diagnostics and the root alive until all page-tool worker
	// bodies and cancellation notifications actually stop using them.
	if n.browser != nil {
		result = errors.Join(result, n.browser.retirePageToolProducers(context.Background()))
	}
	if n.billing != nil {
		n.billing.Close()
	}
	if n.policyParks != nil {
		n.policyParks.Close()
	}
	if n.goals != nil {
		result = errors.Join(result, n.goals.FlushUsageAttribution("shutdown"))
	}
	if n.goalUsage != nil {
		n.goalUsage.Close()
	}
	if n.pricing != nil {
		n.pricing.Close()
	}
	if n.mcpClients != nil {
		result = errors.Join(result, n.mcpClients.Close())
	}
	if n.codexInstall != nil {
		result = errors.Join(result, n.codexInstall.Close())
	}
	if n.presence != nil {
		n.presence.Close()
	}
	if n.discordHost != nil {
		result = errors.Join(result, n.discordHost.Close())
	}
	if n.heartbeats != nil {
		result = errors.Join(result, n.heartbeats.Close())
	}
	if n.alerts != nil {
		n.alerts.Close()
	}
	if n.dag != nil {
		n.dag.Close()
	}
	if n.work != nil {
		n.work.Close()
	}
	result = errors.Join(result, n.closePalaceOwners())
	if n.localModels != nil {
		n.localModels.Close()
	}
	if n.onboardingAPIKey != nil {
		n.onboardingAPIKey.Close()
	}
	if n.workspaceChooser != nil {
		n.workspaceChooser.Close()
	}
	if n.review != nil {
		n.review.Close()
	}
	if n.imports != nil {
		n.imports.Close()
	}
	if n.browser != nil {
		ctx, cancel := context.WithTimeout(context.Background(), windowCloseTimeout)
		result = errors.Join(result, n.browser.Shutdown(ctx))
		cancel()
	}
	return result
}
