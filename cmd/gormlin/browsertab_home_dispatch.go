package main

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (b *browserWiring) finalHomeGuard(intent *tabHomeIntent) func() error {
	return func() error {
		b.mu.Lock()
		defer b.mu.Unlock()
		tab := b.tabs[intent.handle]
		if tab == nil || tab.Key != intent.key || tab.ID != intent.tabID || tab.Secure || tab.homeIntent != intent || tab.navigationIntent != intent.navigation.operation || b.activeHandle != intent.handle {
			return fmt.Errorf("final Home intent or native target superseded")
		}
		return nil
	}
}

func (b *browserWiring) finishFinalHomeNavigation(intent *tabHomeIntent, r seam.BrowserNavigationReceipt) {
	n := intent.navigation
	b.retainTabNavigationReceipt(n, r)
	if r.Outcome == "issued" {
		b.recordFinalHomeIssued(intent, n.operation)
		b.postState()
		b.saveLibrary()
		return
	}
	b.mu.Lock()
	ticket := n.ticket
	b.mu.Unlock()
	if ticket == nil {
		b.cancelUnissuedFinalHome(intent)
		return
	}
	o, _ := ticket.Observe()
	if o.Settled && !o.EffectStarted {
		b.cancelUnissuedFinalHome(intent)
		return
	}
	b.startBrowserSettlement(func() {
		b.observeRetainedTabNavigation(n, func(final seam.BrowserNavigationReceipt, definiteRefusal bool) {
			if final.Outcome == "issued" {
				b.recordFinalHomeIssued(intent, n.operation)
				b.saveLibrary()
			} else if definiteRefusal {
				b.cancelUnissuedFinalHome(intent)
			}
		})
	})
}

func withRetainedTabNavigation(ctx context.Context, n *retainedTabNavigation) context.Context {
	return context.WithValue(ctx, retainedTabNavigationKey{}, n)
}
