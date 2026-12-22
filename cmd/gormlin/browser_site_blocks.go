package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/url"
	"slices"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/browser/origin"
	"github.com/jeffpierce/gormlin/internal/egress"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/shell"
	"github.com/jeffpierce/gormlin/internal/tools"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

type browserSiteBlocks struct {
	mu        sync.Mutex
	operation seam.OpaqueID
	sequence  uint64
	pending   []siteBlockEvent
	changed   chan struct{}
}

type siteBlockEvent struct {
	sequence uint64
	block    browsertools.SiteBlock
}

func (s *browserSiteBlocks) add(operation seam.OpaqueID, block browsertools.SiteBlock) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.operation != operation {
		s.operation, s.pending = operation, nil
	}
	// Keep the result bounded even if a page requests many blocked resources.
	if len(s.pending) < 8 {
		s.sequence++
		s.pending = append(s.pending, siteBlockEvent{sequence: s.sequence, block: block})
	}
	if s.changed != nil {
		close(s.changed)
		s.changed = nil
	}
}

func (s *browserSiteBlocks) watermark() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sequence
}

func (s *browserSiteBlocks) take(ctx context.Context, action string) []browsertools.SiteBlock {
	operation := tools.ExecutionContextFrom(ctx).OperationID
	s.mu.Lock()
	if (s.operation != operation || len(s.pending) == 0) && siteBlockCanFollowDispatch(action) {
		if s.changed == nil {
			s.changed = make(chan struct{})
		}
		changed := s.changed
		s.mu.Unlock()
		// Renderer input/evaluation can reply before CEF sees its request.
		// Longer-running page work can report on the next call of this operation.
		timer := time.NewTimer(150 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-changed:
		case <-timer.C:
		case <-ctx.Done():
		}
		s.mu.Lock()
	}
	defer s.mu.Unlock()
	if s.operation != operation {
		return nil
	}
	blocks := make([]browsertools.SiteBlock, len(s.pending))
	for i := range s.pending {
		blocks[i] = s.pending[i].block
	}
	s.pending = nil
	return blocks
}

func siteBlockCanFollowDispatch(action string) bool {
	switch action {
	case "click_selector", "type_into_selector", "evaluate", "select_option", "handle_dialog", "new_tab":
		return true
	default:
		return false
	}
}

func (s *browserSiteBlocks) watch(operation seam.OpaqueID, watermark uint64) (bool, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.changed == nil {
		s.changed = make(chan struct{})
	}
	if s.operation == operation {
		for _, event := range s.pending {
			if event.sequence > watermark && siteBlockEndsNavigation(event.block.HopKind) {
				return true, s.changed
			}
		}
	}
	return false, s.changed
}

// siteBlockEndsNavigation reports a refusal the navigation wait must return on:
// no new document will arrive, or the one that did was taken away.
func siteBlockEndsNavigation(hop string) bool {
	return hop == string(cef.SiteHopNavigation) || hop == string(cef.SiteHopRedirect) || hop == string(cef.SiteHopCommit)
}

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
		effect = "page_replaced_with_blank"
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
	d.sink.add(d.operation, browsertools.SiteBlock{
		TabID: d.tabID, HopKind: string(r.Hop), Site: host, URL: shell.RedactNavigationURL(r.URL), Rule: rule,
		Cause: cause, Error: err.Error(), Effect: effect, Message: siteBlockMessage(host, err),
	})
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

func (b *browserWiring) takeSiteBlocks(ctx context.Context, action string) []browsertools.SiteBlock {
	blocks := b.siteBlocks.take(ctx, action)
	if len(blocks) == 0 {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	visible := blocks[:0]
	for _, block := range blocks {
		if tab := b.tabByIDLocked(block.TabID); tab != nil && !tab.Secure && (!tab.Private || tab.AgentReadable) {
			visible = append(visible, block)
		}
	}
	return visible
}
