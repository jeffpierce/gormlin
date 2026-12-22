package main

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/egress"
	"github.com/jeffpierce/gormlin/internal/seam"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

// WebRTC connections pass no request hook, so a browser under an agent's site
// rules gets no RTCPeerConnection. That holds for documents made while it is
// driven. A page that was open before can have kept the constructor or a live
// connection, and nothing takes those back, so the agent never acts on one: it
// loads the page again under its rules, or leaves it.

const (
	siteHopWebRTC  = "webrtc"
	siteRuleWebRTC = "does not allow WebRTC, which cannot be checked site by site"
)

var errPageBeforeSiteRules = errors.New("This page was open before your site rules applied to this tab, so it may hold a WebRTC connection they cannot check. " +
	"Navigate to its address, or reload it, to load it under your rules, then act on it. To leave the page as it is, open its address with new_tab instead.")

// siteWebRTC is what one driven browser is known to be. applied: DenyWebRTC
// holds. free: the page showing, and any page made since, was made under it.
type siteWebRTC struct{ applied, free atomic.Bool }

func (s *siteWebRTC) inherit(from *siteWebRTC) {
	s.applied.Store(from.applied.Load())
	s.free.Store(from.applied.Load())
}

// leavesPage reports an action that replaces the page without acting on it.
func leavesPage(action string) bool {
	switch action {
	case "navigate", "home", "back", "forward", "reload":
		return true
	}
	return false
}

func (b *browserWiring) siteRulesFor(agent string) bool {
	rules := b.siteRules.Load()
	if rules == nil {
		return false
	}
	_, configured := egress.ConfiguredFor(rules.rows, agent)
	return configured
}

// checkWebRTCBefore refuses an action on a page made before the rules, before
// anything about the tab changes.
func (b *browserWiring) checkWebRTCBefore(ctx context.Context, id int, next *siteDriver, action string) error {
	if leavesPage(action) || !b.siteRulesFor(next.agent) {
		return nil
	}
	if d := (*b.siteGate.drivers.Load())[id]; d.active() && d.webRTC.free.Load() {
		return nil
	}
	free, err := false, error(nil)
	if action == "handle_dialog" {
		// The page cannot answer while its dialog waits. The browser's own
		// record is enough unless this operation is still leaving that page.
		d := (*b.siteGate.drivers.Load())[id]
		if !d.active() || !d.webRTC.applied.Load() || b.leavingDialog(next.tabID) {
			free, err = b.adapter.host.WebRTCRuled(ctx, id)
		}
	} else {
		free, err = b.adapter.host.WebRTCFree(ctx, id)
	}
	if err == nil && !free {
		err = errPageBeforeSiteRules
	}
	if err != nil {
		b.log.Info("browser site driver", "module", "browser", "receipt", true, "state", "refused", "cause", "page_made_before_site_rules",
			"tab_id", next.tabID, "browser_id", id, "operation_id", next.operation, "agent_id", next.agent, "action", action, "error", err.Error())
	}
	return err
}

func (b *browserWiring) leavingDialog(tabID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, d := range b.pageAccess.dialogs {
		if d.dialog.TabID == tabID && d.dialog.Kind == "beforeunload" {
			return true
		}
	}
	return false
}

// keepFromWebRTC takes WebRTC from the driven browser before the agent's action
// reaches it. On a failure the browser leaves the agent's hands.
func (b *browserWiring) keepFromWebRTC(ctx context.Context, id int, action string, started bool) error {
	d := (*b.siteGate.drivers.Load())[id]
	if !d.active() || d.webRTC.free.Load() {
		return nil
	}
	if !b.siteRulesFor(d.agent) {
		if started {
			b.adapter.host.ReleaseWebRTC(id) // another agent's rule may still hold
		}
		return nil
	}
	err := b.adapter.host.DenyWebRTC(ctx, id)
	if err == nil {
		d.webRTC.applied.Store(true)
		if action == "handle_dialog" {
			return nil
		}
		var free bool
		free, err = b.adapter.host.SettleWebRTC(ctx, id, cef.WebRTCPageWait)
		d.webRTC.free.Store(err == nil && free)
		b.log.Info("browser webrtc blocked", "module", "browser", "receipt", true, "tab_id", d.tabID, "browser_id", id,
			"operation_id", d.operation, "agent_id", d.agent, "action", action, "page_made_under_rules", free, "error", errText(err))
		if leavesPage(action) {
			return nil // a page that does not answer can still be left; the next action asks again
		}
		if err == nil && !free {
			err = errPageBeforeSiteRules
		}
	}
	if err != nil {
		b.siteGate.release("webrtc_not_blocked", func(_ int, o *siteDriver) bool { return o == d })
	}
	return err
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// webRTCNews records a page's refused attempt, and takes away a page that
// arrived with WebRTC. Off CEF's threads.
func (b *browserWiring) webRTCNews(g *siteGate, e cef.WebRTCEvent) {
	d := (*g.drivers.Load())[e.BrowserID]
	if !d.active() {
		if !e.Unruled {
			b.log.Info("browser site blocked", "module", "browser", "receipt", true, "browser_id", e.BrowserID, "hop_kind", siteHopWebRTC,
				"rule", siteRuleWebRTC, "cause", "page_left_by_an_agent", "effect", "connection_refused")
		}
		return
	}
	host, effect, message := "", "connection_refused", "Blocked by your site rules: this page tried to open a WebRTC connection."
	if c := d.commit.Load(); c != nil {
		host = siteURLHost(c.url)
	}
	if e.Unruled {
		effect = effectPageKeptFromAgent
		message = "Blocked by your site rules: this page was made before they applied and may hold a WebRTC connection, so you can't use it. Navigate to it again."
		d.webRTC.free.Store(false)
	}
	b.log.Info("browser site blocked", "module", "browser", "receipt", true, "tab_id", d.tabID, "browser_id", e.BrowserID,
		"operation_id", d.operation, "agent_id", d.agent, "hop_kind", siteHopWebRTC, "url_host", host,
		"rule", siteRuleWebRTC, "cause", string(browsertools.SiteBlockCauseConfiguredRuleDenied), "effect", effect)
	g.tell(d, browsertools.SiteBlock{TabID: d.tabID, HopKind: siteHopWebRTC, Site: host, Rule: siteRuleWebRTC,
		Cause: browsertools.SiteBlockCauseConfiguredRuleDenied, Effect: effect, Message: message})
	if e.Unruled {
		b.blankDrivenPage(d, func() bool { return d.active() })
	}
}

// anySiteRules reports whether some agent has a rule, so its browsers matter.
func (b *browserWiring) anySiteRules() bool {
	rules := b.siteRules.Load()
	return rules != nil && slices.ContainsFunc(rules.rows, func(row seam.AgentEgress) bool {
		_, configured := egress.ConfiguredFor(rules.rows, row.Agent)
		return configured
	})
}

// siteRulesChanged brings browsers already driven under a rule that is new.
// Their pages were made without it.
func (b *browserWiring) siteRulesChanged() {
	if b.siteGate == nil || b.adapter == nil {
		return
	}
	b.adapter.host.ArmWebRTC(b.anySiteRules())
	b.siteRelayRulesChanged()
	for id, d := range *b.siteGate.drivers.Load() {
		if listener := d.sockets.Load(); listener != nil {
			listener.Recheck()
		}
		if !d.active() || d.webRTC.applied.Load() || !b.siteRulesFor(d.agent) {
			continue
		}
		if d.onNewRules != nil {
			d.onNewRules()
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		if err := b.keepFromWebRTC(ctx, id, "navigate", false); err != nil || !d.webRTC.free.Load() {
			b.webRTCNews(b.siteGate, cef.WebRTCEvent{BrowserID: id, Unruled: true})
		}
		cancel()
	}
}
