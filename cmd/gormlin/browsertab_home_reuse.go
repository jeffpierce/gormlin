package main

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/bridge"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type tabHomeReuse struct {
	navigation *retainedTabNavigation
	closed     browserTabState
	url        string
	home       *tabHomeIntent
	completed  bool // protected by b.mu
}
type tabReusePendingError struct{}

func (*tabReusePendingError) Error() string {
	return "The same native reopen attempt is still pending; its prior-page snapshot is retained."
}

func (b *browserWiring) untouchedHomeReuseGuard(claim *tabHomeReuse) func() error {
	return func() error {
		b.mu.Lock()
		defer b.mu.Unlock()
		n := claim.navigation
		tab := b.tabs[n.key.Handle()]
		if tab == nil || tab.Key != n.key || tab.ID != n.tabID || tab.Secure || !tab.untouchedHome || !localHomeAddress(tab.URL) || tab.homeIntent != claim.home || tab.reuseIntent != claim || tab.navigationIntent != n.operation || b.activeHandle != n.key.Handle() || len(b.tabs) != 1 || len(b.tabOrder) != 1 {
			return fmt.Errorf("untouched Home reuse eligibility or newer intent changed")
		}
		return nil
	}
}

func (b *browserWiring) reuseUntouchedHome(ctx context.Context, closed browserTabState, url string) (bool, error) {
	ctx = b.ordinaryEffectContext(ctx)
	b.mu.Lock()
	if err := b.admitOrdinaryMutationLocked(ctx); err != nil {
		b.mu.Unlock()
		return true, err
	}
	var home *browserTabState
	if len(b.tabOrder) == 1 {
		home = b.tabs[b.tabOrder[0]]
	}
	if home == nil || len(b.tabs) != 1 || !home.Key.Valid() || !home.untouchedHome || !localHomeAddress(home.URL) || home.Secure || closed.Secure || b.activeHandle != home.Handle {
		b.mu.Unlock()
		return false, nil
	}
	if home.reuseIntent != nil {
		b.mu.Unlock()
		return true, fmt.Errorf("this Home already has an unsettled reuse attempt")
	}
	claim := &tabHomeReuse{closed: closed, url: url, home: home.homeIntent, navigation: b.newRetainedTabNavigationLocked(home)}
	n := claim.navigation
	n.started = true
	n.guard = b.untouchedHomeReuseGuard(claim)
	n.accepted = func() { b.completeHomeReuse(claim) }
	home.reuseIntent, home.navigationIntent = claim, n.operation
	b.mu.Unlock()
	ctx = cef.WithAdditionalInputGuard(ctx, b.exactTabInputGuard(n.key, n.tabID))
	ctx = withRetainedTabNavigation(withNavigationCause(tools.WithOrigin(ctx, b.toolbarOrigin), "closed_tab_reopen"), n)
	r := b.issueNavigation(ctx, bridge.BrowserActionNavigate, url)
	b.retainTabNavigationReceipt(n, r)
	if r.Outcome == "issued" {
		return true, nil
	}
	b.mu.Lock()
	ticket := n.ticket
	b.mu.Unlock()
	if ticket == nil {
		b.releaseHomeReuse(claim)
		return true, fmt.Errorf("reopen navigation %s: %s", r.Outcome, r.ErrorCode)
	}
	o, _ := ticket.Observe()
	if o.Settled && r.Outcome == "rejected" && !r.EffectStarted {
		b.releaseHomeReuse(claim)
		return true, fmt.Errorf("reopen navigation refused before acceptance")
	}
	b.startBrowserSettlement(func() {
		b.observeRetainedTabNavigation(n, func(final seam.BrowserNavigationReceipt, refused bool) {
			if refused {
				b.releaseHomeReuse(claim)
				b.returnClosedTab(closed)
			}
		})
	})
	return true, &tabReusePendingError{}
}

func (b *browserWiring) releaseHomeReuse(claim *tabHomeReuse) {
	b.mu.Lock()
	if tab := b.tabs[claim.navigation.key.Handle()]; tab != nil && tab.reuseIntent == claim {
		tab.reuseIntent = nil
	}
	b.mu.Unlock()
}

func (b *browserWiring) completeHomeReuse(claim *tabHomeReuse) {
	b.mu.Lock()
	if claim.completed {
		b.mu.Unlock()
		return
	}
	claim.completed = true
	n := claim.navigation
	if tab := b.tabs[n.key.Handle()]; tab != nil && tab.Key == n.key && tab.ID == n.tabID && tab.reuseIntent == claim {
		tab.reuseIntent = nil
		if tab.navigationIntent == n.operation {
			tab.untouchedHome, tab.homeIntent = false, nil
			// A fixed local Home has no page Leave/Stay handler. Retain this
			// accepted GET as replay intent until its native address arrives.
			tab.initialReplayURL, tab.initialReplayAccepted = claim.url, true
			tab.initialReplayObserved, tab.initialReplayCanceled = !localHomeAddress(tab.URL), false
			if claim.closed.Pinned {
				tab.Pinned = true
				tab.pinVersion++
				b.pinnedFirstLocked()
			}
		}
	}
	b.mu.Unlock()
	b.consumeClosedTab(claim.closed)
}
