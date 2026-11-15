package main

import (
	"context"
	"errors"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type retainedTabNavigationKey struct{}
type retainedTabNavigation struct {
	key        cef.BrowserKey
	tabID      string
	operation  seam.OpaqueID
	guard      func() error
	accepted   func()
	started    bool
	ticket     *cef.DispatchTicket
	receipt    seam.BrowserNavigationReceipt
	receiptSet bool
	ready      chan struct{}
}

// Caller holds b.mu. The owner is attached to the existing Home/reuse intent,
// not a second command registry. Its first waiter never owns native lifetime.
func (b *browserWiring) newRetainedTabNavigationLocked(tab *browserTabState) *retainedTabNavigation {
	n := &retainedTabNavigation{key: tab.Key, tabID: tab.ID, operation: seam.NewOpaqueID(), ready: make(chan struct{})}
	n.receipt = seam.BrowserNavigationReceipt{OperationID: n.operation, TargetID: b.targetID, Generation: b.generation,
		ExpectedDocumentRevision: b.observation.DocumentRevision, Action: "navigate", Outcome: "effect_interrupted",
		Completion: "not_confirmed", Association: "not_correlated", IssuedAt: time.Now().UTC()}
	return n
}

func (b *browserWiring) dispatchRetainedTabNavigation(ctx context.Context, n *retainedTabNavigation, url string) error {
	b.mu.Lock()
	if n.ticket == nil {
		n.ticket = b.adapter.host.NavigateBrowser(ctx, n.key, url, n.guard)
	}
	ticket := n.ticket
	b.mu.Unlock()
	o, err := ticket.Wait(ctx)
	if err == nil {
		if n.accepted != nil {
			n.accepted()
		}
		return nil
	}
	var notStarted *cef.NavigationNotStartedError
	if o.Settled && (!o.EffectStarted || errors.As(err, &notStarted)) {
		return &cef.DispatchError{Code: "native_dispatch_rejected", EffectStarted: false, Cause: err}
	}
	return err
}

func (b *browserWiring) retainTabNavigationReceipt(n *retainedTabNavigation, r seam.BrowserNavigationReceipt) {
	b.mu.Lock()
	n.receipt = r
	if !n.receiptSet {
		n.receiptSet = true
		close(n.ready)
	}
	b.mu.Unlock()
}

func (b *browserWiring) joinRetainedTabNavigation(ctx context.Context, n *retainedTabNavigation) seam.BrowserNavigationReceipt {
	select {
	case <-n.ready:
	case <-ctx.Done():
	}
	b.mu.Lock()
	r, ready, ticket := n.receipt, n.receiptSet, n.ticket
	b.mu.Unlock()
	if !ready {
		r.Outcome, r.ErrorCode, r.Error = "effect_interrupted", "retained_navigation_pending", "The same native navigation attempt is still pending; it has not been replayed."
		if ticket != nil {
			o, _ := ticket.Observe()
			r.EffectStarted = o.EffectStarted || o.ExecutionClaimed
		}
	}
	return r
}

func (b *browserWiring) observeRetainedTabNavigation(n *retainedTabNavigation, settle func(seam.BrowserNavigationReceipt, bool)) {
	b.mu.Lock()
	ticket := n.ticket
	b.mu.Unlock()
	if ticket == nil {
		settle(b.joinRetainedTabNavigation(context.Background(), n), false)
		return
	}
	o, err := ticket.Wait(context.Background()) // same ticket, never replay on a waiter deadline
	r := b.joinRetainedTabNavigation(context.Background(), n)
	var noNavigation *cef.NavigationNotStartedError
	definiteRefusal := o.Settled && err != nil && (!o.EffectStarted || errors.As(err, &noNavigation))
	if err == nil {
		if n.accepted != nil {
			n.accepted()
		}
		r.Outcome, r.EffectStarted, r.ErrorCode, r.Error = "issued", true, "", ""
	} else if definiteRefusal {
		r.Outcome, r.EffectStarted, r.ErrorCode, r.Error = "rejected", false, "native_dispatch_rejected", "The native navigation was refused before acceptance."
	} else {
		r.Outcome, r.ErrorCode, r.Error = "effect_interrupted", "native_effect_uncertain", "The native navigation outcome remains uncertain; its prior-page intent is retained."
	}
	r.SettledAt = time.Now().UTC()
	b.retainTabNavigationReceipt(n, r)
	b.mu.Lock()
	if b.lastNavigation != nil && b.lastNavigation.OperationID == n.operation {
		copy := r
		b.lastNavigation = &copy
	}
	b.mu.Unlock()
	settle(r, definiteRefusal)
	b.log.Info("browser retained navigation settled", "module", "browser", "receipt", true,
		"operation_id", n.operation, "tab_id", n.tabID, "browser_key", n.key.String(), "outcome", r.Outcome, "completion", "not_confirmed")
	b.postState()
}
