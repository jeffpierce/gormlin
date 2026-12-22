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

func TestSitePolicyFailureIsLoggedAndReturned(t *testing.T) {
	cases := []struct {
		name, rawURL string
		err          error
		want         browsertools.SiteBlockCause
		message      string
	}{
		{"rule", "https://blocked.example/path?token=secret", &egress.Denied{Rule: "is not on the allowlist"}, browsertools.SiteBlockCauseConfiguredRuleDenied, "Blocked by your site rules: blocked.example is not on the allowlist."},
		{"overloaded", "https://busy.example/", errSiteChecksOverloaded, browsertools.SiteBlockCausePolicyCheckOverloaded, ""},
		{"timeout", "https://slow.example/", context.DeadlineExceeded, browsertools.SiteBlockCausePolicyCheckTimeout, ""},
		{"NXDOMAIN", "https://missing.example/", &net.DNSError{Err: "no such host", Name: "missing.example", IsNotFound: true}, browsertools.SiteBlockCauseDNSNameNotFound, ""},
		{"DNS timeout", "https://slow.example/", &net.DNSError{Err: "i/o timeout", Name: "slow.example", IsTimeout: true}, browsertools.SiteBlockCauseDNSLookupTimeout, ""},
		{"bad URL", "https://%", errors.New("egress: destination is not a valid URL"), browsertools.SiteBlockCauseInvalidURL, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var log bytes.Buffer
			g := &siteGate{log: slog.New(slog.NewTextHandler(&log, nil))}
			blocks := &browserSiteBlocks{}
			g.recordBlock(cef.SiteRequest{Hop: cef.SiteHopRedirect, URL: tc.rawURL},
				&siteDriver{tabID: "tab", agent: "agent", operation: "operation", sink: blocks}, tc.err)
			ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: "operation"})
			returned := blocks.take(ctx, "list_tabs")
			if len(returned) != 1 || returned[0].Cause != tc.want || returned[0].Error != tc.err.Error() || tc.message != "" && returned[0].Message != tc.message {
				t.Fatalf("returned block: %+v", returned)
			}
			for _, want := range []string{"cause=" + string(tc.want), "tab_id=tab", "operation_id=operation", "url_host=", "rule="} {
				if !strings.Contains(log.String(), want) {
					t.Fatalf("%s missing from log: %s", want, log.String())
				}
			}
			if strings.Contains(log.String()+returned[0].URL, "secret") {
				t.Fatal("the URL's query reached the log or the agent")
			}
		})
	}
}
