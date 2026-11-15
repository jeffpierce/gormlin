package main

import "context"

// This is permanent producer retirement, not reversible call cancellation.
// External route/tool producers are joined by the application first. Native
// ingress is disconnected only after the actual native lifetime has ended.
func (b *browserWiring) retirePageToolProducers(ctx context.Context) error {
	if b.adapter != nil && b.adapter.host != nil {
		select {
		case <-b.adapter.host.Retired():
		case <-ctx.Done():
			return ctx.Err()
		}
		b.adapter.host.SetWebMCPSink(nil)
		if err := b.adapter.host.WaitWindowlessRetired(ctx); err != nil {
			return err
		}
	}
	if b.headless != nil {
		if err := b.headless.WaitRetired(ctx); err != nil {
			return err
		}
	}
	if err := b.fetchPumps.wait(ctx); err != nil {
		return err
	}
	select {
	case <-b.stopPagePermissionWork():
	case <-ctx.Done():
		return ctx.Err()
	}
	if b.webmcp != nil {
		b.webmcp.Stop()
		if err := b.webmcp.WaitRetired(ctx); err != nil {
			return err
		}
	}
	// Producer loops may register final fact/presentation children while they
	// stop. Join those sources before observing this transitive body registry.
	if err := b.waitBrowserSettlements(ctx); err != nil {
		return err
	}
	if b.adapter != nil && b.adapter.host != nil {
		return b.adapter.host.WaitDispatchRetired(ctx)
	}
	return nil
}
