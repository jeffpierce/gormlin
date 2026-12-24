package browser

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const (
	clickA    = `{"action":"click_selector","selector":"#a"}`
	clickB    = `{"action":"click_selector","selector":"#b"}`
	typeA     = `{"action":"type_into_selector","selector":"#a","text":"zq"}`
	runScript = `{"action":"evaluate","script":"secretScript()"}`
	readText  = `{"action":"read_page"}`
)

func TestBatchRunsStepsInOrderAndFramesPageContent(t *testing.T) {
	rig := newBatchRig(t, newBatchPage("#a", "#b"))
	result, summary := rig.run(t, rig.ctx, strings.Join([]string{clickA, typeA, `{"action":"select_option","selector":"#b","option_text":"x"}`, runScript, readText, `{"action":"screenshot"}`}, ","))
	if result.IsError || summary.StepsDone != 6 || summary.StoppedAt != nil {
		t.Fatalf("batch = %s", result.Content)
	}
	rig.wantDid(t, "click #a", "click #a", "key #a", "key #a", "select #b", "evaluate", "read")
	var page, image bool
	for _, block := range result.Blocks {
		page = page || strings.Contains(block.Text, "PAGE TEXT") && strings.Contains(block.Text, "BEGIN UNTRUSTED CONTENT") &&
			strings.HasPrefix(block.Text, "actions[4] (read_page) result:")
		image = image || block.Type == tools.BlockTypeImage && block.URI != "" && block.Filename == "call-1-step-5.jpg"
	}
	if !page || !image || strings.Contains(result.Blocks[0].Text, "PAGE TEXT") {
		t.Fatalf("page framed=%v image=%v in %+v", page, image, result.Blocks)
	}
	receipt := rig.receipt(t)
	if receipt["steps_requested"] != 6.0 || receipt["steps_run"] != 6.0 || receipt["cause"] != "all_steps_done" || receipt["elapsed_ms"] == nil {
		t.Fatalf("receipt = %v", receipt)
	}
	logs := rig.logs.String()
	if strings.Contains(logs, "zq") || strings.Contains(logs, "secretScript") {
		t.Fatalf("typed text or script in the log: %s", logs)
	}
	if rig.entered != 1 || strings.Count(logs, `"msg":"browser action dispatch"`) != 6 || strings.Count(logs, `"msg":"unit.end"`) != 7 {
		t.Fatalf("entered %d times; want one entry, and a receipt and a unit per step: %s", rig.entered, logs)
	}
}

func TestBatchStopsAtADeniedStep(t *testing.T) {
	rig := newBatchRig(t, newBatchPage("#a", "#b"), rule("browser.evaluate", seam.PermissionDeny))
	single, err := rig.registry.Run(rig.ctx, tools.ToolCall{ID: "s", Name: "browser", Arguments: []byte(runScript)})
	if err != nil || !single.IsError {
		t.Fatalf("single evaluate = %+v %v", single, err)
	}
	result, summary := rig.run(t, rig.ctx, clickA+","+runScript+","+clickB)
	rig.wantDid(t, "click #a")
	if !result.IsError || statuses(summary) != "done,refused,not_run" || *summary.StoppedAt != 1 || summary.Steps[1].Message != single.Content ||
		summary.Steps[1].Cause != tools.CodeToolPermissionDenied {
		t.Fatalf("batch = %s\nsingle = %s", result.Content, single.Content)
	}
	// The click happened: the record may not say that nothing did.
	outcome, effect, cause := tools.CallOutcome(tools.ToolCall{Name: "browser"}, result)
	if effect != seam.EffectCommitted || outcome == seam.UnitOutcomeRefused || !strings.Contains(cause.Detail, "actions[1] (evaluate)") {
		t.Fatalf("outcome=%s effect=%s cause=%+v", outcome, effect, cause)
	}
	if receipt := rig.receipt(t); receipt["stopped_at"] != 1.0 || receipt["steps_run"] != 2.0 || receipt["cause"] != tools.CodeToolPermissionDenied {
		t.Fatalf("receipt = %v", receipt)
	}
}

func TestBatchRuleOnTheBatchItself(t *testing.T) {
	rig := newBatchRig(t, newBatchPage("#a"), rule("browser.batch", seam.PermissionDeny))
	if result, _ := rig.run(t, rig.ctx, clickA); !result.IsError || !strings.Contains(result.Content, tools.CodeToolPermissionDenied) {
		t.Fatalf("batch = %+v", result)
	}
	rig.wantDid(t)
	rig = newBatchRig(t, newBatchPage("#a"), rule("browser.batch", seam.PermissionAsk))
	rig.asks.allow = true
	if result, _ := rig.run(t, rig.ctx, clickA+","+readText); result.IsError || len(rig.asks.asked) != 1 ||
		!strings.Contains(rig.asks.asked[0], "2 steps: click_selector, read_page") {
		t.Fatalf("asked %q, batch = %+v", rig.asks.asked, result)
	}
}

func TestBatchStepAsksTheOperator(t *testing.T) {
	for _, allow := range []bool{true, false} {
		rig := newBatchRig(t, newBatchPage("#a", "#b"), rule("browser.evaluate", seam.PermissionAsk))
		rig.asks.allow = allow
		result, summary := rig.run(t, rig.ctx, clickA+","+runScript+","+clickB)
		if len(rig.asks.asked) != 1 || !strings.HasPrefix(rig.asks.asked[0], "browser.evaluate ") || !strings.Contains(rig.asks.asked[0], "secretScript") || rig.parked != 1 {
			t.Fatalf("asked %q parked %d: %s", rig.asks.asked, rig.parked, result.Content)
		}
		if allow {
			rig.wantDid(t, "click #a", "evaluate", "click #b")
			if result.IsError || summary.StepsDone != 3 {
				t.Fatalf("allowed: %s", result.Content)
			}
			continue
		}
		rig.wantDid(t, "click #a")
		if !result.IsError || statuses(summary) != "done,refused,not_run" || !strings.Contains(summary.Steps[1].Message, "no, leave it") {
			t.Fatalf("declined: %s", result.Content)
		}
	}
}

func TestBatchKeepsAnUncertainStepUncertain(t *testing.T) {
	page := newBatchPage("#a", "#b")
	page.keyErr = testNativeInputFailure{unconfirmed: true}
	rig := newBatchRig(t, page)
	result, summary := rig.run(t, rig.ctx, clickB+","+typeA+","+clickB)
	rig.wantDid(t, "click #b", "click #a", "key #a")
	if statuses(summary) != "done,failed,not_run" || summary.Steps[1].Effect != "unknown" || summary.Steps[1].Cause != CodeInputDeliveryUnconfirmed ||
		result.Failure == nil || result.Failure.Effect != seam.EffectUnknown || !strings.Contains(summary.Message, "check the page") {
		t.Fatalf("batch = %s failure=%+v", result.Content, result.Failure)
	}
}
