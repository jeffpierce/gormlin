package main

import (
	"context"
	"errors"
	"net"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/browser/sitesocks"
	"github.com/jeffpierce/gormlin/internal/egress"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

// guardPrivateBrowser holds a browser with a profile of its own (headless and
// fetch_page) to its agent's site rules, from before its first request until it
// closes. Its connections all go through one listener of its own, which checks
// what no request callback sees: WebSockets. WebTransport cannot use it, so
// nothing of it leaves.
//
// An agent without site rules gets no listener. If it gets its first rule while
// the browser is open, what the browser already did cannot be taken back, so
// the browser closes.
func (b *browserWiring) guardPrivateBrowser(ctx context.Context, session *cef.FetchSession, d *siteDriver) error {
	if b.siteGate == nil {
		return errSiteGateMissing
	}
	id, ok := cef.SiteBrowserID(session.Key())
	if !ok {
		return errors.New("browser: no live page to apply site rules to")
	}
	d.key, d.headless = session.Key(), true
	if _, err := b.siteGate.drive(id, d); err != nil {
		return err
	}
	if !b.siteRulesFor(d.agent) {
		return nil
	}
	d.webRTC.applied.Store(true)
	if err := b.adapter.host.DenyWebRTC(ctx, id); err != nil {
		return err
	}
	if free, err := b.adapter.host.SettleWebRTC(ctx, id, cef.WebRTCNewBrowserWait); err != nil || !free {
		return errors.Join(errors.New("browser: the new browser could not be kept from WebRTC"), err)
	}
	d.webRTC.free.Store(true)
	listener, err := sitesocks.Listen(sitesocks.Options{Log: b.log, Resolve: b.siteGate.resolve,
		Policies: func(string, int) []egress.ConfiguredPolicy { return b.policiesOf(d.agent) },
		Refused:  func(host string, port int, open bool, err error) { b.socketRefused(id, d, host, port, open, err) }})
	if err != nil {
		return err
	}
	go func() { <-session.Closed(); listener.Close() }()
	d.sockets.Store(listener)
	if err := session.UseProxy(ctx, listener.Port()); err != nil {
		return err
	}
	b.log.Info("browser site listener", "module", "browser", "receipt", true, "state", "listening", "tab_id", d.tabID, "browser_id", id,
		"operation_id", d.operation, "agent_id", d.agent, "port", listener.Port(), "effect", "every_connection_is_checked")
	return nil
}

func (b *browserWiring) socketRefused(id int, d *siteDriver, host string, port int, open bool, err error) {
	// The listener sees where a connection goes, not what it is for. Requests
	// were refused before they got here, so what is left is a WebSocket.
	scheme, effect := "ws://", "connection_refused"
	if port == 443 {
		scheme = "wss://"
	}
	if open {
		effect = "connection_closed"
	}
	r := cef.SiteRequest{BrowserID: id, Known: true, Hop: cef.SiteHopWebSocket, URL: scheme + net.JoinHostPort(host, strconv.Itoa(port)) + "/"}
	b.siteGate.record(func() { b.siteGate.recordBlockAs(r, d, err, effect) })
}

// headlessRulesArrived closes an invisible browser whose agent got its first
// site rule while it was open. The operation's next call opens another.
func (p *headlessBrowsers) headlessRulesArrived(surface *headlessSurface, lease *headlessLease) {
	p.mu.Lock()
	closing := lease.closing
	lease.closing = true
	p.closedForRules[surface.operation] = true
	p.mu.Unlock()
	if closing {
		return
	}
	p.log.Info("browser closed for new site rules", "module", "browser", "receipt", true, "tab_id", surface.targetID,
		"operation_id", surface.operation, "agent_id", lease.agent, "cause", "first_site_rule_while_open", "effect", "next_call_opens_a_new_browser")
	lease.creation.Abandon()
}

// tellClosedForRules puts the reason in the browser that replaces it.
func (p *headlessBrowsers) tellClosedForRules(surface *headlessSurface) {
	p.mu.Lock()
	closed := p.closedForRules[surface.operation]
	delete(p.closedForRules, surface.operation)
	p.mu.Unlock()
	if closed {
		surface.siteBlocks.add(surface.operation, nil, browsertools.SiteBlock{TabID: surface.targetID, HopKind: "browser",
			Rule: "applies from the start of a browser", Cause: browsertools.SiteBlockCauseConfiguredRuleDenied, Effect: "browser_closed",
			Message: "You got your first site rule while your browser was open, so it was closed. This is a new one, with no page or cookies."})
	}
}

func (b *browserWiring) policiesOf(agent string) []egress.ConfiguredPolicy {
	if rules := b.siteRules.Load(); rules != nil {
		if policy, ok := egress.ConfiguredFor(rules.rows, agent); ok {
			return []egress.ConfiguredPolicy{policy}
		}
	}
	return nil
}
