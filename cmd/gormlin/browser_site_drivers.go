package main

import (
	"context"
	"errors"
	"maps"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/browser/origin"
	"github.com/jeffpierce/gormlin/internal/browser/sitesocks"
	"github.com/jeffpierce/gormlin/internal/egress"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// siteDriver is one browser an agent operation drives. It lasts until the
// operation ends, the operator acts on the tab, or the browser closes.
type siteDriver struct {
	key          cef.BrowserKey
	tabID, agent string
	operation    seam.OpaqueID
	done         <-chan struct{}
	headless     bool
	private      bool
	origins      *sync.Map // origins of the pages this operation drove here
	sink         *browserSiteBlocks
	released     atomic.Bool
	commit       atomic.Pointer[siteCommit]
	webRTC       siteWebRTC
	// relay is the operation's part in the relay that carries this tab's
	// connections. A tab that needs one has nothing approved without it.
	relay      atomic.Pointer[siteRelayUse]
	needsRelay bool
	// page is the host this tab is on its way to: a main page was asked for and
	// has not come yet.
	page atomic.Pointer[relayHost]
	// A private browser's (browser_site_private.go): its listener; what to do
	// when its agent gets its first site rule; who hears of a refusal before
	// Chromium does, on CEF's threads.
	sockets    atomic.Pointer[sitesocks.Listener]
	onNewRules func()
	onRefused  func(cef.SiteRequest, error)
}

// siteCommit is the address the driven tab shows. err is read after settled.
type siteCommit struct {
	url     string
	settled chan struct{}
	err     error
}

func (c *siteCommit) settle(err error) {
	if c != nil {
		c.err = err
		close(c.settled)
	}
}

func (d *siteDriver) active() bool {
	if d == nil || d.released.Load() {
		return false
	}
	select {
	case <-d.done:
		return false
	default:
		return true
	}
}

// actsFor remembers the origins a permitted request shows this tab holds, so
// their workers' requests are the agent's too.
func (d *siteDriver) actsFor(r cef.SiteRequest) {
	page := r.Initiator
	if r.Hop != cef.SiteHopResource {
		page = r.URL
	}
	if from := origin.Of(page); from != origin.Unreadable {
		d.origins.Store(from, true)
	}
}

// heads follows the main page: where the tab is going, until something came.
func (d *siteDriver) heads(r cef.SiteRequest) {
	host, port, _, _ := egress.ConfiguredPolicy{}.Target(r.URL)
	switch r.Hop {
	case cef.SiteHopNavigation, cef.SiteHopRedirect:
		key := newRelayHost(host, port)
		d.page.Store(&key)
	case cef.SiteHopCommit:
		d.arrived(newRelayHost(host, port))
	}
}

// arrived ends the way to a page of the host, and reports whether the tab was
// on one.
func (d *siteDriver) arrived(key relayHost) bool {
	page := d.page.Load()
	return page != nil && *page == key && d.page.CompareAndSwap(page, nil)
}

// change replaces the driver map without a lock: Opened and Closed run on CEF's
// UI thread. The native switch follows whichever map is current last.
func (g *siteGate) change(edit func(map[int]*siteDriver)) {
	for {
		old := g.drivers.Load()
		next := maps.Clone(*old)
		edit(next)
		if g.drivers.CompareAndSwap(old, &next) {
			break
		}
	}
	for {
		current := g.drivers.Load()
		cef.SetSiteDriving(len(*current) > 0)
		if g.drivers.Load() == current {
			return
		}
	}
}

// drive puts browser id under the operation's site rules. It reports false when
// the same operation already drives it.
func (g *siteGate) drive(id int, d *siteDriver) (bool, error) {
	if d.done == nil {
		return false, errors.New("the operation has no lifetime, so its site rules could not be lifted")
	}
	if current := (*g.drivers.Load())[id]; current.active() && current.operation == d.operation && current.agent == d.agent {
		return false, nil
	}
	if d.origins == nil {
		d.origins = &sync.Map{}
	}
	g.change(func(m map[int]*siteDriver) { m[id] = d })
	g.logDriver(d, id, "driving", "agent_action")
	g.watchMu.Lock()
	defer g.watchMu.Unlock()
	if watch := (siteWatch{d.done, d.sink}); !g.watched[watch] {
		g.watched[watch] = true
		go func() {
			<-d.done
			g.watchMu.Lock()
			delete(g.watched, watch)
			g.watchMu.Unlock()
			g.release("operation_ended", func(_ int, o *siteDriver) bool { return o.done == d.done })
			d.sink.end(d.operation)
		}()
	}
	return true, nil
}

// release ends the site rules on every matching browser.
func (g *siteGate) release(cause string, match func(int, *siteDriver) bool) {
	var gone map[int]*siteDriver
	g.change(func(m map[int]*siteDriver) {
		gone = map[int]*siteDriver{}
		for id, d := range m {
			if match(id, d) {
				gone[id] = d
				delete(m, id)
			}
		}
	})
	for id, d := range gone {
		d.released.Store(true)
		if g.onReleased != nil {
			g.onReleased(id)
		}
		g.logDriver(d, id, "released", cause)
	}
	if len(gone) > 0 && g.onDriversGone != nil {
		g.onDriversGone()
	}
}

// Opened gives a popup its opener's driver before its first request leaves.
// CEF's UI thread.
func (g *siteGate) Opened(id, opener int) {
	d := (*g.drivers.Load())[opener]
	if opener == 0 || !d.active() {
		return
	}
	popup := &siteDriver{key: d.key, tabID: d.tabID, agent: d.agent, operation: d.operation, done: d.done,
		private: d.private, origins: d.origins, sink: d.sink, needsRelay: d.needsRelay}
	popup.relay.Store(d.relay.Load())
	popup.webRTC.inherit(&d.webRTC) // CEF gave it its opener's rule
	g.change(func(m map[int]*siteDriver) { m[id] = popup })
	g.record(func() { g.logDriver(popup, id, "driving", "opened_by_driven_tab") })
	if !popup.active() { // the operation ended while its popup opened
		g.change(func(m map[int]*siteDriver) { delete(m, id) })
	}
}

// Closed forgets a browser. CEF's UI thread.
func (g *siteGate) Closed(id int) {
	if d := (*g.drivers.Load())[id]; d != nil {
		g.change(func(m map[int]*siteDriver) { delete(m, id) })
		d.released.Store(true)
		if g.onDriversGone != nil {
			g.onDriversGone()
		}
		g.record(func() { g.logDriver(d, id, "released", "browser_closed") })
	}
}

// adopt names the tab a popup became.
func (g *siteGate) adopt(key cef.BrowserKey, tabID string) {
	id, ok := cef.SiteBrowserID(key)
	if d := (*g.drivers.Load())[id]; ok && d.active() {
		tab := &siteDriver{key: key, tabID: tabID, agent: d.agent, operation: d.operation, done: d.done,
			private: d.private, origins: d.origins, sink: d.sink, needsRelay: d.needsRelay}
		tab.relay.Store(d.relay.Load())
		tab.page.Store(d.page.Load())
		tab.commit.Store(d.commit.Load())
		tab.webRTC.inherit(&d.webRTC)
		g.change(func(m map[int]*siteDriver) {
			if m[id] == d {
				m[id] = tab
			}
		})
		g.logDriver(tab, id, "driving", "popup_became_tab")
	}
}

func (g *siteGate) logDriver(d *siteDriver, id int, state, cause string) {
	g.log.Info("browser site driver", "module", "browser", "receipt", true, "state", state, "cause", cause,
		"tab_id", d.tabID, "browser_id", id, "operation_id", d.operation, "agent_id", d.agent)
}

// awaitCommit holds the agent's next call until the page the tab shows passed
// its site check, and refuses it while a refused page is still there.
func (g *siteGate) awaitCommit(ctx context.Context, key cef.BrowserKey) error {
	id, ok := cef.SiteBrowserID(key)
	d := (*g.drivers.Load())[id]
	if !ok || !d.active() {
		return nil
	}
	c := d.commit.Load()
	if c == nil {
		return nil
	}
	timer := time.NewTimer(siteLookupTimeout)
	defer timer.Stop()
	select {
	case <-c.settled:
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return errors.New("The page this tab shows is still being checked against your site rules. Try again.")
	}
	if c.err != nil && d.commit.Load() == c && d.active() {
		return errors.New(siteBlockMessage(siteURLHost(c.url), c.err))
	}
	return nil
}
