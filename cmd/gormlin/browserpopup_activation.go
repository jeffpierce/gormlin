package main

import (
	"context"
	"errors"
	"sync/atomic"
)

var (
	errRestoreGeometrySuperseded  = errors.New("restore geometry superseded")
	errRestoreSelectionSuperseded = errors.New("restore selection superseded")
)

// The first apply plus two fresh stage snapshots covers short bursts of
// layout updates without extending the adoption deadline.
const adoptionPresentationLimit = 3

func retryAdoptionPresentation(ctx context.Context, present func(int) error, retry func(int, error) bool) error {
	for attempt := 1; ; attempt++ {
		err := present(attempt)
		if !errors.Is(err, errRestoreGeometrySuperseded) || attempt == adoptionPresentationLimit || ctx.Err() != nil || !retry(attempt, err) {
			return err
		}
	}
}

func (b *browserWiring) presentPopupActivation(ctx context.Context, a *browserPopupAdoption, attempts *atomic.Int32) error {
	err := retryAdoptionPresentation(ctx, func(attempt int) error {
		if attempts != nil {
			attempts.Store(int32(attempt))
		}
		return b.restoreTabActivation(ctx, &a.activation, a)
	}, func(attempt int, err error) bool {
		if !b.popupAdoptionLive(a) {
			return false
		}
		b.log.Info("browser popup tab presentation retry", "module", "browser", "receipt", true,
			"tab_id", a.tabID, "browser_key", a.key.String(), "attempt", attempt, "error", err)
		return true
	})
	if errors.Is(err, errRestoreSelectionSuperseded) && b.popupAdoptionLive(a) {
		b.log.Info("browser popup tab presentation yielded selection", "module", "browser", "receipt", true,
			"tab_id", a.tabID, "browser_key", a.key.String(), "effect", "tab_retained_in_strip", "error", err)
		return nil
	}
	return err
}

func (b *browserWiring) popupAdoptionLive(a *browserPopupAdoption) bool {
	b.mu.Lock()
	tab := b.tabs[a.key.Handle()]
	live := tab != nil && tab.Key == a.key && tab.ID == a.tabID
	b.mu.Unlock()
	return live && !a.host.BrowserClosed(a.key)
}
