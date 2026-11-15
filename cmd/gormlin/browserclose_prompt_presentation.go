package main

import (
	"context"
	"fmt"
)

type browserSelectionScopeKey struct{}
type browserSelectionScope struct {
	id    uint64
	guard func() error
}

// A per-dialog desired presentation, not another prompt registry. These guards
// also run immediately before each native visibility effect.
func (b *browserWiring) closePromptPresentationContext(ctx context.Context, tabID string, dialogID uint64) (context.Context, error) {
	b.persistence.mu.Lock()
	p := b.persistence.preparation
	quitting := p != nil && !p.declined
	b.persistence.mu.Unlock()
	b.mu.Lock()
	tab := b.tabByIDLocked(tabID)
	if tab == nil {
		b.mu.Unlock()
		return nil, fmt.Errorf("close prompt tab retired")
	}
	key := tab.Key
	b.mu.Unlock()
	guard := func() error {
		b.persistence.mu.Lock()
		current := b.persistence.preparation == p && (!quitting || !p.declined)
		b.persistence.mu.Unlock()
		if !current {
			return fmt.Errorf("close prompt attempt superseded")
		}
		if quitting {
			if o, _ := p.attempt.Observe(); o.Declined {
				return fmt.Errorf("close prompt attempt declined")
			}
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		tab := b.tabs[key.Handle()]
		if tab == nil || tab.Key != key || tab.ID != tabID {
			return fmt.Errorf("close prompt target superseded")
		}
		for _, d := range b.pageAccess.dialogs {
			if d.dialogID == dialogID && d.handle == key.Handle() && d.dialog.TabID == tabID {
				return nil
			}
		}
		return fmt.Errorf("close prompt no longer pending")
	}
	if err := guard(); err != nil {
		return nil, err
	}
	if quitting {
		var err error
		ctx, err = b.adapter.host.ClosePresentationContext(ctx)
		if err != nil {
			return nil, err
		}
	}
	ctx = context.WithValue(ctx, browserSelectionScopeKey{}, browserSelectionScope{id: dialogID, guard: guard})
	ctx = b.adapter.host.JSDialogFocusContext(ctx, dialogID)
	return ctx, nil
}
