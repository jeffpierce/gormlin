package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/egress"
	"github.com/jeffpierce/gormlin/internal/tools"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

func TestBrowserSiteBlocksWatchUsesIssueWatermark(t *testing.T) {
	var blocks browserSiteBlocks
	blocks.add("operation", browsertools.SiteBlock{HopKind: "redirect"})
	watermark := blocks.watermark()
	blocked, _ := blocks.watch("operation", watermark)
	if blocked {
		t.Fatal("a block already pending at issue time was attributed to the new navigation")
	}
	blocks.add("operation", browsertools.SiteBlock{HopKind: "navigation"})
	blocked, _ = blocks.watch("operation", watermark)
	if !blocked {
		t.Fatal("a navigation block added after issue time was not reported")
	}
}

func TestBrowserSiteBlockCauseIsLoggedAndReturned(t *testing.T) {
	var log bytes.Buffer
	blocks := &browserSiteBlocks{}
	b := &browserWiring{log: slog.New(slog.NewTextHandler(&log, nil))}
	owner := sitePolicyOwner{tabID: "tab", agent: "agent", operation: "operation", blocks: blocks}
	b.recordBrowserSiteBlock(owner, "resource", "https://blocked.example/path?token=secret", context.DeadlineExceeded)

	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: "operation"})
	returned := blocks.take(ctx, "list_tabs")
	if len(returned) != 1 || returned[0].Cause != browsertools.SiteBlockCausePolicyCheckTimeout || returned[0].Error != context.DeadlineExceeded.Error() {
		t.Fatalf("policy check cause missing from returned block: %+v", returned)
	}
	if !strings.Contains(log.String(), "cause=policy_check_timeout") || !strings.Contains(log.String(), "error=\"context deadline exceeded\"") {
		t.Fatalf("policy check cause missing from block receipt log: %s", log.String())
	}
}

func TestBrowserSitePolicyFollowsOperationAfterLeaseExpires(t *testing.T) {
	done := make(chan struct{})
	tab := &browserTabState{ID: "tab", siteAgentOperation: "operation", siteAgentID: "agent", siteAgentDone: done}
	b := &browserWiring{tabs: map[cef.Handle]*browserTabState{0: tab}}
	owner := b.sitePolicyOwner(cef.SitePolicyTarget{})
	if owner.operation != "operation" || owner.agent != "agent" {
		t.Fatalf("policy owner lost when no input lease is active: %+v", owner)
	}
	close(done)
	if owner := b.sitePolicyOwner(cef.SitePolicyTarget{}); owner.blocks != nil {
		t.Fatalf("policy remained active after its operation ended: %+v", owner)
	}
}

func TestSitePolicyErrorCauseClassifiesRuleDenial(t *testing.T) {
	var log bytes.Buffer
	b := &browserWiring{log: slog.New(slog.NewTextHandler(&log, nil))}
	owner := sitePolicyOwner{tabID: "tab", agent: "agent", operation: "operation", blocks: &browserSiteBlocks{}}
	b.recordBrowserSiteBlock(owner, "redirect", "https://blocked.example/", &egress.Denied{Rule: "is not on the allowlist"})
	if got := owner.blocks.pending[0].block.Cause; got != browsertools.SiteBlockCauseConfiguredRuleDenied {
		t.Fatalf("unexpected rule denial cause: %s", got)
	}
	if !strings.Contains(log.String(), "cause=configured_rule_denied") {
		t.Fatalf("rule denial cause missing from log: %s", log.String())
	}
}

func TestSitePolicyErrorCauseClassifiesLookupFailures(t *testing.T) {
	cases := []struct {
		name, rawURL string
		err          error
		want         browsertools.SiteBlockCause
	}{
		{"NXDOMAIN", "https://missing.example/", &net.DNSError{Err: "no such host", Name: "missing.example", IsNotFound: true}, browsertools.SiteBlockCauseDNSNameNotFound},
		{"DNS timeout", "https://slow.example/", &net.DNSError{Err: "i/o timeout", Name: "slow.example", IsTimeout: true}, browsertools.SiteBlockCauseDNSLookupTimeout},
		{"bad URL", "https://%", errors.New("egress: destination is not a valid URL"), browsertools.SiteBlockCauseInvalidURL},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var log bytes.Buffer
			blocks := &browserSiteBlocks{}
			b := &browserWiring{log: slog.New(slog.NewTextHandler(&log, nil))}
			owner := sitePolicyOwner{tabID: "tab", agent: "agent", operation: "operation", blocks: blocks}
			b.recordBrowserSiteBlock(owner, "redirect", tc.rawURL, tc.err)
			if got := blocks.pending[0].block.Cause; got != tc.want {
				t.Fatalf("unexpected policy failure cause: got %s want %s", got, tc.want)
			}
			if !strings.Contains(log.String(), "cause="+string(tc.want)) {
				t.Fatalf("policy failure cause missing from log: %s", log.String())
			}
		})
	}
}
