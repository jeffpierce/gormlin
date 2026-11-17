package modeldiscovery

import "github.com/jeffpierce/gormlin/internal/statewatch"

// SubscribeInventory returns a signal raised whenever a route's model listing
// succeeds (finishRoute): the inventory ExactPricingIdentities reads moved.
func (a *Authority) SubscribeInventory() *statewatch.Signal {
	if a == nil {
		return statewatch.NewSignal()
	}
	return a.inventory.Subscribe()
}
