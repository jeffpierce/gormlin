package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/url"
	"slices"

	"github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/browser/origin"
	"github.com/jeffpierce/gormlin/internal/egress"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/shell"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

// effectPageKeptFromAgent: the refused page may still show, and every call that
// would act on it is refused.
const effectPageKeptFromAgent = "page_kept_from_agent"

func (g *siteGate) record(write func()) {
	select {
	case g.records <- write:
	default:
		go write() // a flood of refusals never makes a CEF thread wait
	}
}

// refuse records one refusal for the log and the agent. Any thread.
func (g *siteGate) refuse(c siteCheck, d *siteDriver, err error) {
	c.commit.settle(err)
	for _, asked := range c.drivers {
		if host, port, _, _ := (egress.ConfiguredPolicy{}).Target(c.request.URL); host != "" {
			asked.relay.Load().refuse(host, port)
		}
	}
	if d.onRefused != nil {
		d.onRefused(c.request, err)
	}
	g.record(func() {
		g.recordBlock(c.request, d, err)
		if g.onBlocked != nil {
			g.onBlocked(c, d)
		}
	})
}

func (g *siteGate) recordBlock(r cef.SiteRequest, d *siteDriver, err error) {
	effect := "request_cancelled"
	if r.Hop == cef.SiteHopCommit {
		// awaitCommit refuses the page from now on. Whether it could be replaced
		// is known, and logged, later (confirmBlank).
		effect = effectPageKeptFromAgent
	}
	g.recordBlockAs(r, d, err, effect)
}

func (g *siteGate) recordBlockAs(r cef.SiteRequest, d *siteDriver, err error, effect string) {
	rule, cause := browserSiteBlockFailure(r.URL, err)
	host := siteURLHost(r.URL)
	args := []any{"module", "browser", "receipt", true, "tab_id", d.tabID, "operation_id", d.operation,
		"agent_id", d.agent, "hop_kind", string(r.Hop), "url_host", host, "rule", rule, "cause", cause,
		"error", err.Error(), "effect", effect}
	if r.Hop == cef.SiteHopWorker {
		from, shared := siteURLHost(r.Initiator), "false"
		switch {
		case r.Initiator == opaqueInitiator:
			from, shared = "opaque", "unknown"
		case r.BrowserID == 0 && g.operatorTabOn != nil && g.operatorTabOn(origin.Of(r.Initiator), r.PrivateProfile):
			shared = "true"
		}
		args = append(args, "initiator_host", from, "operator_tab_same_origin", shared)
	}
	g.log.Info("browser site blocked", args...)
	g.tell(d, browsertools.SiteBlock{
		TabID: d.tabID, HopKind: string(r.Hop), Site: host, URL: shell.RedactNavigationURL(r.URL), Rule: rule,
		Cause: cause, Error: err.Error(), Effect: effect, Message: siteBlockMessage(host, err),
	})
}

// tell queues a refusal for the driving agent's next call.
func (g *siteGate) tell(d *siteDriver, block browsertools.SiteBlock) {
	if forgot, count := d.sink.add(d.operation, d.done, block); count > 0 {
		g.log.Warn("browser site blocks forgotten", "module", "browser", "receipt", true, "operation_id", forgot, "count", count,
			"limit", siteBlockOperations, "cause", "too_many_operations_with_unread_refusals", "effect", "that_agent_is_not_told_of_them")
	}
}

// logUnattributed records a request that was allowed because nothing says which
// tab it serves, while an agent was driving some other one.
func (g *siteGate) logUnattributed(drivers map[int]*siteDriver, r cef.SiteRequest, rule string) {
	g.record(func() {
		operations := map[seam.OpaqueID]bool{}
		for _, d := range drivers {
			if d.active() {
				operations[d.operation] = true
			}
		}
		if len(operations) == 0 {
			return
		}
		g.log.Warn("cef.site_policy_unattributed", "module", "browser", "receipt", true, "tab_id", "unknown",
			"browser_id", r.BrowserID, "hop_kind", string(r.Hop), "url_host", siteURLHost(r.URL),
			"initiator_host", siteURLHost(r.Initiator), "rule", rule, "cause", rule,
			"operation_id", slices.Sorted(maps.Keys(operations)), "effect", "request_allowed")
	})
}

// siteBlockMessage is the refusal in words an agent can repeat to the person.
func siteBlockMessage(host string, err error) string {
	var denied *egress.Denied
	if errors.As(err, &denied) {
		return fmt.Sprintf("Blocked by your site rules: %s %s.", host, denied.Rule)
	}
	return fmt.Sprintf("Blocked: %s could not be checked against your site rules (%s).", host, err)
}

func browserSiteBlockFailure(rawURL string, err error) (string, browsertools.SiteBlockCause) {
	rule := "configured policy check failed"
	var denied *egress.Denied
	if errors.As(err, &denied) {
		return denied.Rule, browsertools.SiteBlockCauseConfiguredRuleDenied
	}
	if errors.Is(err, errSiteChecksOverloaded) {
		return rule, browsertools.SiteBlockCausePolicyCheckOverloaded
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return rule, browsertools.SiteBlockCausePolicyCheckTimeout
	}
	if _, parseErr := url.Parse(rawURL); parseErr != nil {
		return rule, browsertools.SiteBlockCauseInvalidURL
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		switch {
		case dnsErr.IsTimeout:
			return rule, browsertools.SiteBlockCauseDNSLookupTimeout
		case dnsErr.IsNotFound:
			return rule, browsertools.SiteBlockCauseDNSNameNotFound
		default:
			return rule, browsertools.SiteBlockCauseDNSLookupFailed
		}
	}
	return rule, browsertools.SiteBlockCausePolicyCheckFailed
}

func (b *browserWiring) takeSiteBlocks(ctx context.Context, action string) browsertools.SiteBlocks {
	taken := b.siteBlocks.take(ctx, action)
	b.mu.Lock()
	defer b.mu.Unlock()
	visible := taken.Blocks[:0]
	for _, block := range taken.Blocks {
		if tab := b.tabByIDLocked(block.TabID); tab != nil && !tab.Secure && (!tab.Private || tab.AgentReadable) {
			visible = append(visible, block)
		}
	}
	taken.Blocks = visible
	return taken
}
