package main

import (
	"context"
	"errors"
)

func (n *windowNormal) closePartial() error {
	if n == nil {
		return nil
	}
	var result error
	if n.billing != nil {
		n.billing.Close()
	}
	if n.policyParks != nil {
		n.policyParks.Close()
	}
	if n.discordHost != nil {
		result = errors.Join(result, n.discordHost.Close())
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
	if n.heartbeats != nil {
		result = errors.Join(result, n.heartbeats.Close())
	}
	if n.presence != nil {
		n.presence.Close()
	}
	if n.dag != nil {
		n.dag.Close()
	}
	if n.work != nil {
		n.work.Close()
	}
	if n.alerts != nil {
		n.alerts.Close()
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
	if n.authority != nil {
		n.authority.Close()
	}
	return result
}
