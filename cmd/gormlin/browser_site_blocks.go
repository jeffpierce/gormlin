package main

import (
	"context"
	"errors"
	"net"
	"net/url"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/egress"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/shell"
	"github.com/jeffpierce/gormlin/internal/tools"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

type headlessSiteOwner struct {
	surface *headlessSurface
	agent   string
}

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
			if event.sequence > watermark && (event.block.HopKind == "navigation" || event.block.HopKind == "redirect") {
				return true, s.changed
			}
		}
	}
	return false, s.changed
}

type sitePolicyOwner struct {
	tabID, agent string
	operation    seam.OpaqueID
	blocks       *browserSiteBlocks
}

func (b *browserWiring) sitePolicyOwner(target cef.SitePolicyTarget) sitePolicyOwner {
	if target.Headless {
		if b.headless == nil {
			return sitePolicyOwner{}
		}
		if value, ok := b.headless.siteOwners.Load(target.Key); ok {
			owner := value.(headlessSiteOwner)
			return sitePolicyOwner{owner.surface.targetID, owner.agent, owner.surface.operation, &owner.surface.siteBlocks}
		}
		return sitePolicyOwner{}
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	tab := b.tabs[target.Key.Handle()]
	if tab == nil || tab.Key != target.Key {
		// A popup can start loading before its adopted tab is published.
		tab = b.tabs[target.Opener.Handle()]
		if tab == nil || tab.Key != target.Opener {
			return sitePolicyOwner{}
		}
	}
	if tab.siteAgentOperation == "" || tab.siteAgentID == "" || siteOperationEnded(tab.siteAgentDone) {
		return sitePolicyOwner{}
	}
	return sitePolicyOwner{tab.ID, tab.siteAgentID, tab.siteAgentOperation, &b.siteBlocks}
}

func siteOperationEnded(done <-chan struct{}) bool {
	if done == nil {
		return false
	}
	select {
	case <-done:
		return true
	default:
		return false
	}
}

func (b *browserWiring) restoreSiteWorkerAfterOperation(handle cef.Handle, operation seam.OpaqueID, done <-chan struct{}) {
	<-done
	b.mu.Lock()
	tab := b.tabs[handle]
	restore := tab != nil && tab.siteAgentOperation == operation
	if restore {
		tab.siteAgentOperation, tab.siteAgentID, tab.siteAgentDone = "", "", nil
	}
	b.mu.Unlock()
	if restore {
		b.restoreSiteWorkerBypass(handle, "agent_operation_ended")
	}
}

func (b *browserWiring) restoreSiteWorkerBypass(handle cef.Handle, cause string) {
	if b.adapter == nil || b.adapter.host == nil || handle == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err := b.adapter.host.SetServiceWorkerBypass(ctx, handle, false)
	if err != nil {
		b.log.Warn("browser service worker policy restore failed", "module", "browser", "receipt", true,
			"handle", handle, "cause", cause, "error", err.Error(), "effect", "service_worker_bypass_may_remain_enabled")
		return
	}
	b.log.Info("browser service worker policy restored", "module", "browser", "receipt", true,
		"handle", handle, "cause", cause, "effect", "operator_page_behavior_restored")
}

// blockBrowserSite runs on CEF UI and IO threads. The lookup uses the current
// ownership and policy and never calls back into CEF. Bound DNS preflights so
// a resolver delay cannot indefinitely hold either native thread.
func (b *browserWiring) blockBrowserSite(target cef.SitePolicyTarget, hop, rawURL string) bool {
	owner := b.sitePolicyOwner(target)
	if owner.blocks == nil || b.egress == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err := b.egress.CheckConfiguredURL(ctx, owner.agent, rawURL)
	if err == nil || b.sitePolicyOwner(target) != owner {
		return false
	}
	b.recordBrowserSiteBlock(owner, hop, rawURL, err)
	return true
}

func (b *browserWiring) recordBrowserSiteBlock(owner sitePolicyOwner, hop, rawURL string, err error) {
	rule, cause := browserSiteBlockFailure(rawURL, err)
	host := ""
	if parsed, err := url.Parse(rawURL); err == nil {
		host = parsed.Hostname()
	}
	b.log.Info("browser site blocked", "module", "browser", "receipt", true,
		"tab_id", owner.tabID, "operation_id", owner.operation, "hop_kind", hop,
		"url_host", host, "rule", rule, "cause", cause, "error", err.Error(), "effect", "request_cancelled")
	owner.blocks.add(owner.operation, browsertools.SiteBlock{
		TabID: owner.tabID, HopKind: hop, URL: shell.RedactNavigationURL(rawURL), Rule: rule,
		Cause: cause, Error: err.Error(), Effect: "request_cancelled",
	})
}

func browserSiteBlockFailure(rawURL string, err error) (string, browsertools.SiteBlockCause) {
	rule := "configured policy check failed"
	var denied *egress.Denied
	if errors.As(err, &denied) {
		return denied.Rule, browsertools.SiteBlockCauseConfiguredRuleDenied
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
