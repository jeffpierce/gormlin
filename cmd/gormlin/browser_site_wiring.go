package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/browser/origin"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

var errSiteGateMissing = errors.New("browser: site rules are not wired, so the agent may not drive a page")

// newBrowserSiteGate builds the gate for this browser. host retires it.
func (b *browserWiring) newBrowserSiteGate(host *cef.Host) *siteGate {
	g := newSiteGate(b.log, b.siteRules.Load, host.Retired())
	g.operatorTabOn = b.operatorTabOn
	g.onBlocked = b.siteBlocked
	g.onReleased = host.ReleaseWebRTC
	host.SetWebRTCNews(func(e cef.WebRTCEvent) { g.record(func() { b.webRTCNews(g, e) }) })
	return g
}

// startSiteGate connects the site rules to the engine before any agent tool can
// run.
func (b *browserWiring) startSiteGate(host *cef.Host, g *siteGate) {
	b.siteGate = g
	g.start()
	host.SetSiteGate(g)
	host.ArmWebRTC(b.anySiteRules())
}

// driveSiteTab puts the tab at handle under the calling operation's site rules
// before the agent's action reaches it.
func (b *browserWiring) driveSiteTab(ctx context.Context, handle cef.Handle, action string) error {
	execution := tools.ExecutionContextFrom(ctx)
	if b.siteGate == nil {
		return errSiteGateMissing
	}
	b.mu.Lock()
	tab := b.tabs[handle]
	if tab == nil {
		b.mu.Unlock()
		return errors.New("browser: the tab closed before its site rules applied")
	}
	d := &siteDriver{key: tab.Key, tabID: tab.ID, agent: browserEgressAgent(ctx), operation: execution.OperationID,
		done: execution.OperationDone, private: tab.Private, sink: &b.siteBlocks, origins: &sync.Map{}}
	b.mu.Unlock()
	id, ok := cef.SiteBrowserID(d.key)
	if !ok {
		return errors.New("browser: the tab has no live page to apply site rules to")
	}
	if err := b.checkWebRTCBefore(ctx, id, d, action); err != nil {
		return err
	}
	started, err := b.siteGate.drive(id, d)
	if err == nil {
		err = b.keepFromWebRTC(ctx, id, action, started)
	}
	if err != nil || !started {
		return err
	}
	// Pages already open here may have workers. The rules above already hold
	// for the page itself while this reads which origins it shows.
	readCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	urls, err := b.adapter.host.FrameURLs(readCtx, d.key)
	if err != nil {
		b.siteGate.release("page_origins_unreadable", func(_ int, o *siteDriver) bool { return o == d })
		return err
	}
	for _, url := range urls {
		if from := origin.Of(url); from != origin.Unreadable {
			d.origins.Store(from, true)
		}
	}
	return nil
}

// driveSiteDialog applies the site rules to the tab whose page the agent is
// about to let continue. An unknown dialog is the answer's to report.
func (b *browserWiring) driveSiteDialog(ctx context.Context, dialogID string) error {
	b.mu.Lock()
	var handle cef.Handle
	for _, d := range b.pageAccess.dialogs {
		if d.dialog.ID == dialogID {
			if tab := b.tabByIDLocked(d.dialog.TabID); tab != nil {
				handle = tab.Handle
			}
		}
	}
	b.mu.Unlock()
	if handle == 0 {
		return nil
	}
	return b.driveSiteTab(ctx, handle, "handle_dialog")
}

// driveSites holds an invisible browser to its agent's site rules for its whole
// life. Its request context is its own, so its workers are attributed exactly.
func (p *headlessBrowsers) driveSites(surface *headlessSurface, lease *headlessLease) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return p.wiring.guardPrivateBrowser(ctx, surface.session.FetchSession, &siteDriver{tabID: surface.targetID, agent: lease.agent,
		operation: surface.operation, done: lease.done, sink: &surface.siteBlocks,
		onNewRules: func() { p.headlessRulesArrived(surface, lease) }})
}

// siteBlocked takes a refused page off a driven tab. The address changed before
// the refusal, so the page came from memory or a worker's cache.
func (b *browserWiring) siteBlocked(c siteCheck, d *siteDriver) {
	if c.commit == nil {
		return
	}
	b.blankDrivenPage(d, func() bool { return d.commit.Load() == c.commit && d.active() })
}

func (b *browserWiring) blankDrivenPage(d *siteDriver, still func() bool) {
	if d.headless || b.adapter == nil {
		return
	}
	ticket := b.adapter.host.NavigateBrowser(context.Background(), d.key, "about:blank", func() error {
		if !still() {
			return errors.New("browser: the tab moved on from the refused page")
		}
		return nil
	})
	go func() {
		if _, err := ticket.Wait(context.Background()); err != nil {
			b.log.Warn("browser blocked page not replaced", "module", "browser", "receipt", true, "tab_id", d.tabID,
				"operation_id", d.operation, "cause", err.Error(), "effect", "agent_calls_on_this_page_are_refused")
		}
	}()
}

// operatorTabOn reports whether a tab no agent drives shows this origin: a
// refused shared-worker request may have been that tab's.
func (b *browserWiring) operatorTabOn(from string, private bool) bool {
	driven := map[string]bool{}
	for _, d := range *b.siteGate.drivers.Load() {
		driven[d.tabID] = d.active()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, tab := range b.tabs {
		if !driven[tab.ID] && !tab.Secure && tab.Private == private && origin.Of(tab.URL) == from {
			return true
		}
	}
	return false
}

// markOperatorBrowserAction marks the driving operation, as MarkOperatorActed.
// When the person sends the driven tab somewhere, the tab is theirs again and
// its site rules end. Other controls (a new tab, zoom, pinning) leave the page
// the agent opened where it was, so its requests stay checked.
func (b *browserWiring) markOperatorBrowserAction(action, tabID string) seam.OpaqueID {
	switch strings.TrimPrefix(strings.TrimPrefix(action, "keyboard_"), "go_") {
	case "navigate", "home", "back", "forward", "reload", "reload_hard":
		b.releaseSiteTabs("operator_navigated", func(d *siteDriver) bool { return d.tabID == tabID })
	}
	return b.ownership.MarkOperatorActed(action, tabID)
}

func (b *browserWiring) releaseSiteTabs(cause string, match func(*siteDriver) bool) {
	if b.siteGate != nil {
		b.siteGate.release(cause, func(_ int, d *siteDriver) bool { return !d.headless && match(d) })
	}
}

// awaitSiteCommit keeps an agent off a page whose address is not cleared yet.
// Moving away from it, or to another tab, needs no clearance.
func (b *browserWiring) awaitSiteCommit(ctx context.Context, action string) error {
	switch action {
	case "navigate", "home", "back", "forward", "stop", "list_tabs", "new_tab", "switch_tab", "close_tab", "handle_dialog":
		return nil
	}
	if b.siteGate == nil {
		return nil
	}
	b.mu.Lock()
	var key cef.BrowserKey
	if tab := b.activeTabLocked(); tab != nil {
		key = tab.Key
	}
	b.mu.Unlock()
	return b.siteGate.awaitCommit(ctx, key)
}
