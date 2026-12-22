package main

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

func takeBlocks(s *browserSiteBlocks, operation seam.OpaqueID) browsertools.SiteBlocks {
	return s.take(tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: operation}), "list_tabs")
}

func isClosed(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

func TestSiteBlocksOfTwoOperationsStayApart(t *testing.T) {
	var s browserSiteBlocks
	s.add("first", nil, browsertools.SiteBlock{HopKind: "resource", Site: "one.example"})
	s.add("second", nil, browsertools.SiteBlock{HopKind: "resource", Site: "two.example"})
	s.add("first", nil, browsertools.SiteBlock{HopKind: "resource", Site: "three.example"})
	if got := takeBlocks(&s, "first").Blocks; len(got) != 2 || got[0].Site != "one.example" || got[1].Site != "three.example" {
		t.Errorf("the first operation read %+v", got)
	}
	if got := takeBlocks(&s, "second").Blocks; len(got) != 1 || got[0].Site != "two.example" {
		t.Errorf("the second operation read %+v", got)
	}
}

func TestSiteBlocksKeepANavigationPastTheLimit(t *testing.T) {
	var s browserSiteBlocks
	s.add("operation", nil, browsertools.SiteBlock{HopKind: "redirect", Site: "before.example"})
	refused, stop := s.awaitRefusal("operation", "tab")
	defer stop()
	other, stopOther := s.awaitRefusal("other", "tab")
	defer stopOther()
	otherTab, stopOtherTab := s.awaitRefusal("operation", "other tab")
	defer stopOtherTab()
	for i := range 20 {
		s.add("operation", nil, browsertools.SiteBlock{HopKind: "resource", Site: fmt.Sprint(i)})
	}
	if isClosed(refused) {
		t.Fatal("an earlier refusal, or a resource's, ended the navigation wait")
	}
	s.add("operation", nil, browsertools.SiteBlock{TabID: "tab", HopKind: "navigation", Site: "stopped.example"})
	if !isClosed(refused) {
		t.Error("the navigation wait did not learn of its refusal")
	}
	if isClosed(other) || isClosed(otherTab) {
		t.Error("another operation's or tab's navigation wait ended")
	}
	got := takeBlocks(&s, "operation")
	if len(got.Blocks) != siteBlocksKept || got.Blocks[0].Site != "before.example" || got.Blocks[siteBlocksKept-1].Site != "stopped.example" {
		t.Errorf("the agent read %+v", got.Blocks)
	}
	if got.LeftOut != 14 { // 22 refusals, 8 listed
		t.Errorf("%d refusals reported as left out", got.LeftOut)
	}
}

func TestSiteBlocksEndWithTheirOperation(t *testing.T) {
	var s browserSiteBlocks
	done := make(chan struct{})
	s.add("operation", done, browsertools.SiteBlock{HopKind: "resource"})
	close(done)
	s.end("operation")
	s.add("operation", done, browsertools.SiteBlock{HopKind: "resource"})
	if len(s.operations) != 0 || len(s.order) != 0 {
		t.Fatalf("%d queues outlived their operation", len(s.operations))
	}
	for i := range siteBlockOperations {
		s.add(seam.OpaqueID(fmt.Sprint(i)), nil, browsertools.SiteBlock{})
	}
	if forgot, count := s.add("one more", nil, browsertools.SiteBlock{}); forgot != "0" || count != 1 || len(s.operations) != siteBlockOperations {
		t.Fatalf("over the limit: forgot %q (%d), %d queues", forgot, count, len(s.operations))
	}
}

// An operation can drive the person's tabs and an invisible browser of its own.
func TestSiteBlocksEndEverywhereTheOperationDrove(t *testing.T) {
	g, _ := testSiteGate(t)
	done := make(chan struct{})
	visible, tabs := testDriver(done)
	invisible, own := testDriver(done)
	for id, d := range map[int]*siteDriver{7: visible, 8: invisible} {
		if _, err := g.drive(id, d); err != nil {
			t.Fatal(err)
		}
		d.sink.add(d.operation, done, browsertools.SiteBlock{HopKind: "resource"})
	}
	close(done)
	for _, sink := range []*browserSiteBlocks{tabs, own} {
		for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			sink.mu.Lock()
			left := len(sink.operations)
			sink.mu.Unlock()
			if left == 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("a queue outlived its operation")
			}
		}
	}
}

func TestSiteBlankIsConfirmedByThePageThatCame(t *testing.T) {
	done := make(chan struct{})
	d, _ := testDriver(done)
	refused := &siteCommit{url: "http://refused.example/"}
	d.commit.Store(&siteCommit{url: "about:blank"})
	if err := d.confirmBlank(refused); err != nil {
		t.Errorf("the blank page came: %v", err)
	}
	d.commit.Store(&siteCommit{url: "http://other.example/"})
	if err := d.confirmBlank(refused); err == nil {
		t.Error("another page counted as the blank one")
	}
	d.commit.Store(refused)
	close(done)
	if err := d.confirmBlank(refused); err == nil {
		t.Error("the refused page counted as replaced")
	}
}
