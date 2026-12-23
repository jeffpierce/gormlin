package browser

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/dom"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestBatchStopsWhenAClickReplacesTheDocument(t *testing.T) {
	page := newBatchPage("#a", "#b")
	page.onClick = func(string) { page.document = pageDocument("2") }
	rig := newBatchRig(t, page)
	result, summary := rig.run(t, rig.ctx, clickA+","+runScript+","+clickB)
	rig.wantDid(t, "click #a")
	if !result.IsError || statuses(summary) != "done,failed,not_run" || summary.Steps[1].Cause != CodePageReplaced {
		t.Fatalf("batch = %s", result.Content)
	}
	if receipt := rig.receipt(t); receipt["cause"] != CodePageReplaced || receipt["effect"] != "committed" {
		t.Fatalf("receipt = %v", receipt)
	}
}

// The card can stay open for minutes; the page is checked after the answer.
func TestBatchStepIsNotDoneOnAPageThatChangedUnderTheCard(t *testing.T) {
	page := newBatchPage("#a")
	rig := newBatchRig(t, page, rule("browser.evaluate", seam.PermissionAsk))
	rig.asks.allow, rig.asks.open = true, func() { page.document = pageDocument("2") }
	_, summary := rig.run(t, rig.ctx, clickA+","+runScript)
	rig.wantDid(t, "click #a")
	if statuses(summary) != "done,failed" || summary.Steps[1].Cause != CodePageReplaced {
		t.Fatalf("summary = %+v", summary)
	}
}

// A script that slipped into the new document ran, and the record says so.
func TestBatchScriptOnTheNewDocumentIsUncertain(t *testing.T) {
	page := newBatchPage("#a")
	page.script = func(string) dom.Evaluation {
		return dom.Evaluation{Context: pageDocument("2"), Value: `"NEW PAGE"`}
	}
	rig := newBatchRig(t, page)
	result, summary := rig.run(t, rig.ctx, runScript+","+clickA)
	rig.wantDid(t, "evaluate")
	if summary.Steps[0].Cause != CodePageReplaced || summary.Steps[0].Effect != "unknown" || strings.Contains(result.Content, "NEW PAGE") ||
		result.Failure == nil || result.Failure.Effect != seam.EffectUnknown {
		t.Fatalf("batch = %s failure=%+v", result.Content, result.Failure)
	}
}

func TestBatchWaitsForALateSelector(t *testing.T) {
	page := newBatchPage("#a")
	page.onPoll = func(polls int) { page.present["#b"] = polls >= 4 }
	rig := newBatchRig(t, page)
	result, _ := rig.run(t, rig.ctx, clickA+","+clickB)
	rig.wantDid(t, "click #a", "click #b")
	if result.IsError || page.polls < 4 {
		t.Fatalf("polls=%d batch=%s", page.polls, result.Content)
	}
	// A single call keeps its behaviour: it does not wait.
	page.polls = 0
	single, _ := rig.registry.Run(rig.ctx, tools.ToolCall{ID: "s", Name: "browser", Arguments: []byte(`{"action":"click_selector","selector":"#no"}`)})
	if !single.IsError || page.polls != 0 {
		t.Fatalf("single call polled %d times: %s", page.polls, single.Content)
	}
}

func TestBatchSelectorThatNeverAppears(t *testing.T) {
	page := newBatchPage("#a")
	rig := newBatchRig(t, page)
	started := time.Now()
	result, summary := rig.run(t, rig.ctx, clickA+","+clickB)
	waited := time.Since(started)
	rig.wantDid(t, "click #a")
	if waited < batchSelectorWait || waited > batchSelectorWait+3*time.Second {
		t.Errorf("waited %s, want about %s", waited, batchSelectorWait)
	}
	if !result.IsError || summary.Steps[1].Cause != CodeTarget || !strings.Contains(summary.Steps[1].Message, "could not be resolved") {
		t.Fatalf("batch = %s", result.Content)
	}
}

func TestBatchWaitEndsWhenTheDocumentIsReplaced(t *testing.T) {
	page := newBatchPage()
	page.onPoll = func(polls int) {
		if polls == 2 {
			page.document = pageDocument("2")
		}
	}
	rig := newBatchRig(t, page)
	_, summary := rig.run(t, rig.ctx, clickB)
	if page.polls != 2 || summary.Steps[0].Cause != CodePageReplaced {
		t.Fatalf("polls=%d summary=%+v", page.polls, summary)
	}
}

// The stop lands during the wait, after the first click acted.
func TestBatchStoppedDuringAWait(t *testing.T) {
	page := newBatchPage("#a")
	rig := newBatchRig(t, page)
	ctx, cancel := context.WithCancel(rig.ctx)
	defer cancel()
	page.onPoll = func(polls int) {
		if polls == 2 { // the first poll is #a's
			time.AfterFunc(50*time.Millisecond, cancel)
		}
	}
	finished := make(chan struct{})
	execution := tools.ExecutionContextFrom(ctx)
	execution.EnterTool = func(context.Context, string, bool) (func(context.Context) error, error) {
		return func(context.Context) error { close(finished); return nil }, nil
	}
	started := time.Now()
	result, _ := rig.run(t, tools.WithExecutionContext(ctx, execution), clickA+","+clickB)
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("the stop took %s", elapsed)
	}
	outcome, effect, _ := tools.CallOutcome(tools.ToolCall{Name: "browser"}, result)
	if !result.IsError || !strings.Contains(result.Content, "1 of 2 steps") || outcome != seam.UnitOutcomeCancelled || effect != seam.EffectUnknown {
		t.Fatalf("outcome=%s effect=%s result=%+v", outcome, effect, result)
	}
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("the wait outlived the stop")
	}
	rig.wantDid(t, "click #a")
	if receipt := rig.receipt(t); receipt["cause"] != "stopped" || receipt["stopped_at"] != 1.0 {
		t.Fatalf("receipt = %v", receipt)
	}
}

// A step can still be working when a stop gives control back. The batch's
// host call stays counted until that step has ended.
func TestBatchHoldsItsHostCallUntilTheStepUnderWayEnds(t *testing.T) {
	page := newBatchPage()
	rig := newBatchRig(t, page)
	ctx, cancel := context.WithCancel(rig.ctx)
	defer cancel()
	release, finished := make(chan struct{}), make(chan struct{})
	page.script = func(string) dom.Evaluation {
		cancel()
		<-release
		return dom.Evaluation{Context: page.document}
	}
	execution := tools.ExecutionContextFrom(ctx)
	execution.EnterTool = func(context.Context, string, bool) (func(context.Context) error, error) {
		return func(context.Context) error { close(finished); return nil }, nil
	}
	result, _ := rig.run(t, tools.WithExecutionContext(ctx, execution), runScript+","+clickA)
	if !strings.Contains(result.Content, "may have acted") {
		t.Errorf("result = %s", result.Content)
	}
	select {
	case <-finished:
		t.Error("the host call was released while its step still ran")
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("the host call was never released")
	}
}

// The person's own click ends the batch, even when the next step only reads:
// the agent would see that read after the later steps had acted.
func TestBatchStopsWhenTheOperatorTookOver(t *testing.T) {
	page := newBatchPage("#a", "#b")
	rig := newBatchRig(t, page)
	mark := false
	page.onClick = func(string) { mark = true }
	rig.family.TakeOperatorMark = func(context.Context, string, bool) (string, bool) {
		taken := mark
		mark = false
		return "reload", taken
	}
	_, summary := rig.run(t, rig.ctx, clickA+","+readText+","+clickB)
	rig.wantDid(t, "click #a")
	if statuses(summary) != "done,failed,not_run" || summary.Steps[1].Cause != CodeOperatorTookOver {
		t.Fatalf("summary = %+v", summary)
	}
}
