package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/settingsfile"
	"github.com/jeffpierce/gormlin/internal/tools"
	webmcptools "github.com/jeffpierce/gormlin/internal/tools/webmcp"
	"github.com/jeffpierce/gormlin/internal/webmcp"
)

type countingWebMCPPage struct{ posts atomic.Int32 }

func (p *countingWebMCPPage) Post(context.Context, int32, seam.BrowserReadContext, string, string) error {
	p.posts.Add(1)
	return nil
}

// countingWebMCPTabs counts how often the service asks about the operator's tabs.
type countingWebMCPTabs struct {
	browserWebMCPTabs
	reads atomic.Int32
}

func (c *countingWebMCPTabs) Active() (webmcp.ActiveTab, bool) {
	c.reads.Add(1)
	return c.browserWebMCPTabs.Active()
}

func (c *countingWebMCPTabs) Lookup(handle int32) (webmcp.ActiveTab, bool) {
	c.reads.Add(1)
	return c.browserWebMCPTabs.Lookup(handle)
}

// operatorPageWithTool is the operator's open tab, whose page registered the
// tool "order", behind the real service and the real tool family.
func operatorPageWithTool(t *testing.T) (*webmcptools.Family, *browserWiring, *countingWebMCPPage, *countingWebMCPTabs) {
	t.Helper()
	gate, _ := testSiteGate(t)
	tab := &browserTabState{ID: "operator-tab", Handle: 1, URL: "https://shop.test/"}
	b := &browserWiring{log: gate.log, siteGate: gate, tabs: map[cef.Handle]*browserTabState{1: tab}, activeHandle: 1}
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	page, tabs := &countingWebMCPPage{}, &countingWebMCPTabs{browserWebMCPTabs: browserWebMCPTabs{b: b}}
	svc, err := webmcp.New(context.Background(), webmcp.Config{Pages: page, Tabs: tabs, Settings: settingsfile.New(files, gate.log),
		Palace: struct{ webmcp.Palace }{}, RedactURL: func(url string) string { return url }, Log: gate.log})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Stop)
	send := func(kind, body string) {
		svc.PageMessage(seam.WebMCPPageMessage{Handle: 1, FrameURL: tab.URL, Type: kind, Body: body,
			Context: seam.BrowserReadContext{BrowserID: 1, FrameID: "f", RendererID: "r", ContextID: "c"}})
	}
	send(seam.WebMCPMsgHello, `{"secure":true}`)
	send(seam.WebMCPMsgTools, `{"seq":1,"tools":[{"name":"order","description":"Orders it","input_schema":{},"kind":"imperative",`+
		`"annotations":{"read_only":false,"untrusted_content":false,"consequential":false,"debugging":false}}]}`)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		listed, err := svc.List(context.Background())
		if err == nil && len(listed.Tools) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the page's tool never arrived: %+v, %v", listed, err)
		}
	}
	tabs.reads.Store(0)
	return &webmcptools.Family{Host: svc, AgentsMayAct: func() (bool, string) { return true, "" },
		BeginAction: b.beginWebMCPAgentAction}, b, page, tabs
}

func webMCPRun(t *testing.T, origin *seam.AcceptedOrigin) context.Context {
	done := make(chan struct{})
	t.Cleanup(func() { close(done) })
	return tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: "op", StandingAgentID: "agent",
		OperationDone: done, AcceptedOrigin: origin})
}

const (
	webMCPListArgs = `{"action":"list"}`
	webMCPCallArgs = `{"action":"call","tool":"order"}`
)

// A worker browses in an invisible browser of its own, so the page the operator
// has open is not its to list or call.
func TestWebMCPWorkerNeverReachesTheOperatorsTab(t *testing.T) {
	for _, args := range []string{webMCPListArgs, webMCPCallArgs} {
		t.Run(args, func(t *testing.T) {
			family, b, page, tabs := operatorPageWithTool(t)
			ctx := webMCPRun(t, &seam.AcceptedOrigin{Kind: "work", Work: &seam.AcceptedWorkOrigin{OriginKind: "child"}})
			result, err := family.Dispatch(ctx, tools.ToolCall{ID: "tc", Arguments: json.RawMessage(args)})
			var refused *webmcptools.Error
			if !errors.As(err, &refused) || !strings.Contains(refused.Message, "webmcp_list and webmcp_call are unavailable") {
				t.Errorf("a worker's call was not refused: err=%v result=%s", err, result.Content)
			}
			if reads, posts, driven := tabs.reads.Load(), page.posts.Load(), len(*b.siteGate.drivers.Load()); reads != 0 || posts != 0 || driven != 0 {
				t.Errorf("the operator's tab was touched: reads=%d posts=%d driven=%d", reads, posts, driven)
			}
		})
	}
}

// The operator's own run still lists the open page's tools, and its call still
// goes on to that tab: it stops here only because the test's tab has no native
// browser to put under site rules.
func TestWebMCPOperatorRunUsesTheOpenTab(t *testing.T) {
	family, _, _, _ := operatorPageWithTool(t)
	ctx := webMCPRun(t, &seam.AcceptedOrigin{Kind: "local-gui"})
	listed, err := family.Dispatch(ctx, tools.ToolCall{ID: "tc1", Arguments: json.RawMessage(webMCPListArgs)})
	if err != nil || !strings.Contains(listed.Content, "order") {
		t.Fatalf("list: %v %s", err, listed.Content)
	}
	_, err = family.Dispatch(ctx, tools.ToolCall{ID: "tc2", Arguments: json.RawMessage(webMCPCallArgs)})
	if err == nil || !strings.Contains(err.Error(), "no live page to apply site rules to") {
		t.Fatalf("call did not reach the open tab's site rules: %v", err)
	}
}
