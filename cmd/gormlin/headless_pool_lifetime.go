package main

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

// publishLease joins creation independently of the first tool-call waiter. A
// later call on the same operation observes this result, never another create.
func (p *headlessBrowsers) publishLease(operation seam.OpaqueID, lease *headlessLease, started time.Time) {
	defer p.workerRetired()
	o, err := lease.creation.Wait(context.Background())
	var surface *headlessSurface
	if err == nil {
		surface = newHeadlessSurface(o.Session, operation, p.log, p.readSnapshots())
		p.tellClosedForRules(surface)
		err = p.driveSites(surface, lease)
	}
	p.mu.Lock()
	lease.surface = surface
	select {
	case <-lease.done:
		lease.closing = true
	default:
	}
	if p.leases[operation] != lease {
		lease.closing = true
	}
	lease.err = err
	if err == nil && !lease.closing {
		lease.family = &browsertools.Family{
			AdmitMutation: func(ctx context.Context, _ string) (context.Context, error) {
				select {
				case <-lease.done:
					return ctx, errors.New("headless browser: owning operation has ended")
				default:
				}
				return ctx, surface.alive()
			},
			Navigation: p.wiring.headlessNavigation(surface), NewTab: surface.newTab,
			Host: surface, DOM: headlessDOM{surface: surface}, Objects: p.objects, Policy: tools.TierPolicy{},
			Document: surface.pageDocument, GuardFileNavigation: surface.guardFileNavigation,
			Snapshots:  p.readSnapshots(),
			SiteBlocks: surface.siteBlocks.take,
		}
	}
	retained, closing := len(p.leases), lease.closing
	close(lease.ready)
	p.mu.Unlock()
	if err != nil || closing {
		lease.creation.Abandon()
		p.log.Warn("headless browser creation not available", "module", "browser", "receipt", true,
			"operation_id", operation, "browser_key", o.Key.String(), "effect_started", o.EffectStarted,
			"terminal", o.Terminal, "effect", "retain_reservation_until_native_retirement", "cause", err)
		return
	}
	p.log.Info("headless browser leased", "module", "browser", "receipt", true,
		"operation_id", operation, "handle", o.Session.Handle(), "browser_key", o.Key.String(),
		"retained", retained, "elapsed_ms", time.Since(started).Milliseconds())
}

// release transfers operation completion to the retained windowless cleanup
// driver. Five seconds is only a reporting bound, never capacity retirement.
func (p *headlessBrowsers) release(operation seam.OpaqueID, lease *headlessLease) {
	defer p.workerRetired()
	select {
	case <-lease.done:
	case <-lease.creation.Retired():
	}
	p.mu.Lock()
	lease.closing = true
	p.mu.Unlock()
	lease.creation.Abandon()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case <-lease.creation.Retired():
	case <-timer.C:
		o, _ := lease.creation.Observe()
		var closeErr error
		var closeStarted bool
		if o.Close != nil {
			c, _ := o.Close.Observe()
			closeErr, closeStarted = c.Error, c.EffectStarted
		}
		p.log.Warn("headless browser retirement not confirmed", "module", "browser", "receipt", true,
			"operation_id", operation, "browser_key", o.Key.String(), "creation_effect_started", o.EffectStarted,
			"close_effect_started", closeStarted, "effect", "browser_capacity_remains_reserved", "cause", errors.Join(o.Error, closeErr))
		<-lease.creation.Retired()
	}
	// Publication may still be completing when native retirement arrives.
	// Join it before reading surface, then join that surface's event consumer.
	<-lease.ready
	if lease.surface != nil {
		<-lease.surface.retired
	}
	p.mu.Lock()
	if p.leases[operation] == lease {
		delete(p.leases, operation)
	}
	select {
	case <-lease.done:
		delete(p.closedForRules, operation)
	default:
	}
	retained := len(p.leases)
	p.mu.Unlock()
	o, _ := lease.creation.Observe()
	p.log.Info("headless browser reservation released", "module", "browser", "receipt", true,
		"operation_id", operation, "browser_key", o.Key.String(), "created", o.Created,
		"closed", o.Closed, "retained", retained)
}

func (p *headlessBrowsers) workerRetired() {
	p.mu.Lock()
	p.workers--
	close(p.changed)
	p.changed = make(chan struct{})
	p.mu.Unlock()
}

// WaitRetired joins all result publishers and operation cleanup owners after
// ordinary producers and the Host have retired. It never starts a close retry.
func (p *headlessBrowsers) WaitRetired(ctx context.Context) error {
	if p == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		p.mu.Lock()
		pending, changed := p.workers, p.changed
		p.mu.Unlock()
		if pending == 0 {
			return nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
