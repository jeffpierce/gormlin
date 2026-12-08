package main

import (
	"context"
	"errors"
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
	pending   []browsertools.SiteBlock
	changed   chan struct{}
}

func (s *browserSiteBlocks) add(operation seam.OpaqueID, block browsertools.SiteBlock) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.operation != operation {
		s.operation, s.pending = operation, nil
	}
	// Keep the result bounded even if a page requests many blocked resources.
	if len(s.pending) < 8 {
		s.pending = append(s.pending, block)
	}
	if s.changed != nil {
		close(s.changed)
		s.changed = nil
	}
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
	blocks := s.pending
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

func (s *browserSiteBlocks) watch(operation seam.OpaqueID) (bool, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.changed == nil {
		s.changed = make(chan struct{})
	}
	if s.operation == operation {
		for _, block := range s.pending {
			if block.HopKind == "navigation" || block.HopKind == "redirect" {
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

	owner := b.ownerSnapshot()
	if owner.State != seam.BrowserOwnerAgent || owner.Owner == nil {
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
	if tab.siteAgentOperation != owner.Owner.OperationID {
		return sitePolicyOwner{}
	}
	return sitePolicyOwner{tab.ID, string(owner.Owner.StandingAgentID), owner.Owner.OperationID, &b.siteBlocks}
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
	rule := "configured policy check failed"
	var denied *egress.Denied
	if errors.As(err, &denied) {
		rule = denied.Rule
	}
	host := ""
	if parsed, err := url.Parse(rawURL); err == nil {
		host = parsed.Hostname()
	}
	b.log.Info("browser site blocked", "module", "browser", "receipt", true,
		"tab_id", owner.tabID, "operation_id", owner.operation, "hop_kind", hop,
		"url_host", host, "rule", rule, "effect", "request_cancelled")
	owner.blocks.add(owner.operation, browsertools.SiteBlock{
		TabID: owner.tabID, HopKind: hop, URL: shell.RedactNavigationURL(rawURL), Rule: rule, Effect: "request_cancelled",
	})
	return true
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
