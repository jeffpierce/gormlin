package main

import (
	"bytes"
	"context"
	"log/slog"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

type siteGateLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *siteGateLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *siteGateLog) waitFor(t *testing.T, want string) string {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		l.mu.Lock()
		text := l.buf.String()
		l.mu.Unlock()
		if strings.Contains(text, want) {
			return text
		}
		if time.Now().After(deadline) {
			t.Fatalf("log never showed %q:\n%s", want, text)
		}
	}
}

func testSiteGate(t *testing.T, rows ...seam.AgentEgress) (*siteGate, *siteGateLog) {
	t.Helper()
	log, retired := &siteGateLog{}, make(chan struct{})
	rules := &siteRules{rows: rows}
	g := newSiteGate(slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug})),
		func() *siteRules { return rules }, retired)
	g.resolve = func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
	}
	t.Cleanup(func() { g.Stop(); close(retired) })
	return g, log
}

func allowOnly(hosts ...string) seam.AgentEgress {
	return seam.AgentEgress{Agent: "agent", Mode: seam.EgressAllowlist, Allow: hosts}
}

func testDriver(done <-chan struct{}) (*siteDriver, *browserSiteBlocks) {
	sink := &browserSiteBlocks{}
	return &siteDriver{tabID: "tab", agent: "agent", operation: "operation", done: done, sink: sink}, sink
}

func waitBlocks(t *testing.T, sink *browserSiteBlocks) []browsertools.SiteBlock {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		sink.mu.Lock()
		var blocks []browsertools.SiteBlock
		if queue := sink.operations["operation"]; queue != nil {
			blocks = append(blocks, queue.pending...)
		}
		sink.mu.Unlock()
		if len(blocks) > 0 {
			return blocks
		}
	}
	t.Fatal("no block reached the agent")
	return nil
}

// A CEF thread calls Check, so a name without a verdict must never be resolved
// there: the call returns while the resolver is stuck, and the request is held.
func TestSiteGateReturnsPendingWithoutLookup(t *testing.T) {
	g, _ := testSiteGate(t, seam.AgentEgress{Agent: "agent", Mode: seam.EgressDenyPrivate})
	unblock := make(chan struct{})
	g.resolve = func(context.Context, string) ([]net.IPAddr, error) {
		<-unblock
		return []net.IPAddr{{IP: net.ParseIP("10.0.0.1")}}, nil
	}
	g.start()
	d, sink := testDriver(make(chan struct{}))
	if _, err := g.drive(7, d); err != nil {
		t.Fatal(err)
	}
	request := cef.SiteRequest{BrowserID: 7, Known: true, Hop: cef.SiteHopResource, URL: "https://inside.example/a", Ticket: &cef.SiteTicket{}}
	started := time.Now()
	if got := g.Check(request); got != cef.SitePending {
		t.Fatalf("verdict %v, want pending", got)
	}
	if took := time.Since(started); took > time.Second {
		t.Fatalf("Check waited %v for the resolver", took)
	}
	close(unblock)
	if blocks := waitBlocks(t, sink); blocks[0].Site != "inside.example" || blocks[0].Rule != "is private" {
		t.Fatalf("held request settled as %+v", blocks)
	}
	if got := g.Check(request); got != cef.SiteDeny {
		t.Fatalf("second request verdict %v, want an immediate refusal", got)
	}
}

func TestSiteGateRefusesNilOperationLifetime(t *testing.T) {
	g, _ := testSiteGate(t)
	d, _ := testDriver(nil)
	if _, err := g.drive(7, d); err == nil || len(*g.drivers.Load()) != 0 {
		t.Fatal("an operation without a lifetime was allowed to drive")
	}
}

func TestSiteGateReleasesWhenOperationEnds(t *testing.T) {
	g, log := testSiteGate(t, allowOnly("allowed.example"))
	g.start()
	done := make(chan struct{})
	d, _ := testDriver(done)
	if _, err := g.drive(7, d); err != nil {
		t.Fatal(err)
	}
	g.Opened(8, 7)
	for _, id := range []int{7, 8} {
		if got := g.Check(cef.SiteRequest{BrowserID: id, Known: true, Hop: cef.SiteHopNavigation, URL: "https://other.example/"}); got != cef.SiteDeny {
			t.Fatalf("browser %d: verdict %v while the agent drives", id, got)
		}
	}
	close(done)
	if got := g.Check(cef.SiteRequest{BrowserID: 7, Known: true, Hop: cef.SiteHopNavigation, URL: "https://other.example/"}); got != cef.SiteAllow {
		t.Fatalf("verdict %v after the operation ended", got)
	}
	log.waitFor(t, "state=released cause=operation_ended")
	if left := len(*g.drivers.Load()); left != 0 {
		t.Fatalf("%d drivers left after the operation ended", left)
	}
}

func TestSiteGateWorkerAttributionByOrigin(t *testing.T) {
	g, log := testSiteGate(t, allowOnly("app.example"))
	g.operatorTabOn = func(string, bool) bool { return true }
	g.start()
	d, _ := testDriver(make(chan struct{}))
	if _, err := g.drive(7, d); err != nil {
		t.Fatal(err)
	}
	d.origins.Store("https://app.example", true)
	worker := cef.SiteRequest{Hop: cef.SiteHopWorker, URL: "https://tracker.example/x", Initiator: "https://app.example/"}
	if got := g.Check(worker); got != cef.SiteDeny {
		t.Fatalf("worker of the driven page: verdict %v", got)
	}
	line := log.waitFor(t, "hop_kind=worker")
	for _, want := range []string{"initiator_host=app.example", "operator_tab_same_origin=true", "url_host=tracker.example", "operation_id=operation"} {
		if !strings.Contains(line, want) {
			t.Errorf("%s missing from %s", want, line)
		}
	}
	worker.Initiator = "null"
	if got := g.Check(worker); got != cef.SiteDeny {
		t.Fatalf("a worker with an opaque origin: verdict %v", got)
	}
	log.waitFor(t, "initiator_host=opaque operator_tab_same_origin=unknown")
	worker.Initiator = "https://mail.example/"
	if got := g.Check(worker); got != cef.SiteAllow {
		t.Fatalf("a worker of the operator's own site: verdict %v", got)
	}
	worker.Initiator, worker.PrivateProfile = "https://app.example/", true
	if got := g.Check(worker); got != cef.SiteAllow {
		t.Fatalf("the same site's worker in another profile: verdict %v", got)
	}
}

func TestSiteGateLogsUnattributedBrowser(t *testing.T) {
	g, log := testSiteGate(t, allowOnly("app.example"))
	g.start()
	d, _ := testDriver(make(chan struct{}))
	if _, err := g.drive(7, d); err != nil {
		t.Fatal(err)
	}
	if got := g.Check(cef.SiteRequest{BrowserID: 9, Known: true, Hop: cef.SiteHopResource, URL: "https://quiet.example/"}); got != cef.SiteAllow {
		t.Fatalf("the operator's tab: verdict %v", got)
	}
	if got := g.Check(cef.SiteRequest{BrowserID: 42, Hop: cef.SiteHopResource, URL: "https://lost.example/x"}); got != cef.SiteAllow {
		t.Fatalf("unknown browser: verdict %v", got)
	}
	line := log.waitFor(t, "cef.site_policy_unattributed")
	if !strings.Contains(line, "browser_id=42") || !strings.Contains(line, "url_host=lost.example") || !strings.Contains(line, "operation_id=[operation]") {
		t.Fatalf("unattributed receipt incomplete: %s", line)
	}
	if strings.Contains(line, "quiet.example") {
		t.Fatal("the operator's own request was logged")
	}
}

// A refused page that came from memory is already showing: the agent's next
// call must not read it.
func TestSiteGateCommitRefusalHoldsAgentOffPage(t *testing.T) {
	g, _ := testSiteGate(t, allowOnly("allowed.example"))
	replaced := make(chan siteCheck, 1)
	g.onBlocked = func(c siteCheck, _ *siteDriver) { replaced <- c }
	g.start()
	d, sink := testDriver(make(chan struct{}))
	if _, err := g.drive(7, d); err != nil {
		t.Fatal(err)
	}
	g.Check(cef.SiteRequest{BrowserID: 7, Known: true, Hop: cef.SiteHopCommit, URL: "https://other.example/old"})
	if c := <-replaced; c.commit == nil || c.commit.err == nil {
		t.Fatal("the refused page was not handed on for replacement")
	}
	if blocks := waitBlocks(t, sink); blocks[0].HopKind != "commit" || blocks[0].Effect != effectPageKeptFromAgent {
		t.Fatalf("commit refusal: %+v", blocks)
	}
	if c := d.commit.Load(); c.err == nil {
		t.Fatal("the agent could still read the refused page")
	}
	g.Check(cef.SiteRequest{BrowserID: 7, Known: true, Hop: cef.SiteHopCommit, URL: "about:blank"})
	if c := d.commit.Load(); c.err != nil {
		t.Fatalf("the blank page stayed refused: %v", c.err)
	}
}

// A fetched page ends before the operation that asked for it. Its end releases
// its own browser and hears of a refusal before Chromium does.
func TestSiteGateReleasesOneLifetime(t *testing.T) {
	g, _ := testSiteGate(t, allowOnly("allowed.example"))
	g.start()
	page, _ := testDriver(make(chan struct{}))
	closed := make(chan struct{})
	fetched, _ := testDriver(closed)
	var told string
	fetched.onRefused = func(r cef.SiteRequest, err error) { told = siteBlockMessage(siteURLHost(r.URL), err) }
	for id, d := range map[int]*siteDriver{7: page, 8: fetched} {
		if _, err := g.drive(id, d); err != nil {
			t.Fatal(err)
		}
	}
	if g.Check(cef.SiteRequest{BrowserID: 8, Known: true, Hop: cef.SiteHopRedirect, URL: "https://other.example/"}) != cef.SiteDeny ||
		told != "Blocked by your site rules: other.example is not on the allowlist." {
		t.Fatalf("the fetch was told %q", told)
	}
	close(closed)
	for deadline := time.Now().Add(3 * time.Second); (*g.drivers.Load())[8] != nil; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the closed fetch kept its driver")
		}
	}
	if !(*g.drivers.Load())[7].active() {
		t.Fatal("the end of a fetch released the operation's own tab")
	}
}
