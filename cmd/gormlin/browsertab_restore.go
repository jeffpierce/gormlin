package main

import (
	"context"
	"errors"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const finalTabRestoreTimeout = 20 * time.Second

type browserFinalHomeRestore struct {
	state         browserTabRestoreState
	saved         []seam.BrowserTab
	running, done bool
}

func (b *browserWiring) restoreFinalTabIfNone(closed cef.Handle, source string) {
	b.mu.Lock()
	none := len(b.tabOrder) == 0 && !b.shuttingDown
	b.mu.Unlock()
	if !none || b.adapter == nil || b.adapter.host == nil || b.browserWindowTearingDown() || b.sessionSaveFenced() || b.secureRetirementPending() {
		return
	}
	b.persistence.mu.Lock()
	owner := b.persistence.finalHome
	if owner != nil && !owner.running {
		for _, row := range owner.state.rows {
			if row.creation != nil {
				o, _ := row.creation.Observe()
				if o.Closed || (row.key.Valid() && b.adapter.host.BrowserClosed(row.key)) {
					owner.done = true
				}
			}
		}
	} // actual terminal loss permits a fresh replacement; an elapsed wait does not
	if owner == nil || owner.done {
		id := string(seam.NewOpaqueID())
		owner = &browserFinalHomeRestore{state: browserTabRestoreState{onlyIfEmpty: true}, saved: []seam.BrowserTab{{ID: id, URL: localBrowserHomeURL, Title: "Home"}}}
		b.persistence.finalHome = owner
	}
	if owner.running {
		b.persistence.mu.Unlock()
		return
	}
	owner.running = true
	b.persistence.mu.Unlock()
	work, finish, err := b.beginOrdinaryDriver(context.Background())
	if err != nil {
		b.persistence.mu.Lock()
		owner.running = false
		b.persistence.mu.Unlock()
		return
	}
	b.startBrowserSettlement(func() { defer finish(); b.restoreFinalTab(work, owner, closed, source) })
}

func (b *browserWiring) restoreFinalTab(work context.Context, owner *browserFinalHomeRestore, closed cef.Handle, source string) {
	ctx, cancel := context.WithTimeout(work, finalTabRestoreTimeout)
	err := b.resumeSavedTabs(ctx, b.adapter.host, &owner.state, owner.saved, owner.saved[0].ID)
	cancel()
	if (errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)) && work.Err() == nil {
		b.mu.Lock()
		if len(b.tabOrder) == 0 || !b.attached {
			b.stateError = "Opening Home is still pending; its native creation owner is retained."
		}
		b.mu.Unlock()
		b.postState()
		// Continue the same tickets after the display wait, never a new browser on
		// timeout. A manual tab that wins first makes this internal Home unneeded.
		err = b.resumeSavedTabs(work, b.adapter.host, &owner.state, owner.saved, owner.saved[0].ID)
	}
	b.persistence.mu.Lock()
	owner.running = false
	owner.done = err == nil
	b.persistence.mu.Unlock()
	if err != nil {
		b.mu.Lock()
		if len(b.tabOrder) == 0 || !b.attached {
			b.stateError = "Home could not be restored. Open a new tab to retry; the pending native owner has not been discarded."
		}
		b.mu.Unlock()
		b.log.Warn("browser final Home restore retained failure", "module", "browser", "receipt", true, "closed_native_handle", closed, "source", source, "effect", "browser_home_unavailable")
		b.postState()
		return
	}
	b.mu.Lock()
	target := b.tabByIDLocked(owner.saved[0].ID)
	current := target != nil && target.Handle == b.activeHandle
	b.mu.Unlock()
	outcome := "superseded_by_current_tab"
	if current {
		outcome = "issued"
	}
	b.log.Info("browser final Home restore reconciled", "module", "browser", "receipt", true, "source", source, "tab_id", owner.saved[0].ID, "outcome", outcome, "completion", "native_dispatch_only")
	b.saveLibrary()
	b.postState()
}
