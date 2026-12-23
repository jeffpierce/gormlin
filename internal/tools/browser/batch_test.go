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

func TestInvalidStepRefusesTheWholeBatch(t *testing.T) {
	for name, tc := range map[string]struct{ step, want string }{
		"action not allowed": {`{"action":"navigate","url":"https://example.test/"}`, `actions[1]: "navigate" cannot run in a batch; a step is one of ` + batchActions},
		"nested batch":       {`{"action":"batch","actions":[]}`, "actions[1]"},
		"missing selector":   {`{"action":"click_selector"}`, "actions[1] (click_selector): selector is required"},
		"missing text":       {`{"action":"type_into_selector","selector":"#a"}`, "text is required"},
		"unknown field":      {`{"action":"click_selector","selector":"#a","wait":1}`, `"wait" is not accepted`},
		"bad scroll":         {`{"action":"scroll","direction":"down","amount":"5"}`, "amount must be"},
		"bad paging":         {`{"action":"read_page","limit":0}`, "limit must be"},
		"no option":          {`{"action":"select_option","selector":"#a"}`, "option_text or option_value"},
		"empty script":       {`{"action":"evaluate","script":" "}`, "script is required"},
		"not an object":      {`"click"`, "actions[1] must be an object"},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newBatchRig(t, newBatchPage("#a", "#b"))
			result, _ := rig.run(t, rig.ctx, clickA+","+tc.step)
			if !result.IsError || !strings.Contains(result.Content, tc.want) || !strings.Contains(result.Content, "Nothing was run") {
				t.Error(result.Content)
			}
			rig.wantDid(t)
			if receipt := rig.receipt(t); receipt["cause"] != "invalid_arguments" || receipt["steps_run"] != 0.0 {
				t.Errorf("receipt = %v", receipt)
			}
		})
	}
	rig := newBatchRig(t, newBatchPage("#a"))
	for _, steps := range []string{"", strings.Repeat(clickA+",", maxBatchSteps) + clickA} {
		if result, _ := rig.run(t, rig.ctx, steps); !result.IsError || !strings.Contains(result.Content, "1 to 20 steps") {
			t.Errorf("step count: %s", result.Content)
		}
	}
	result, _ := rig.registry.Run(rig.ctx, tools.ToolCall{ID: "c", Name: "browser", Arguments: []byte(`{"action":"batch","selector":"#a","actions":[` + clickA + `]}`)})
	if !result.IsError {
		t.Error("batch took an option of its own")
	}
	rig.wantDid(t)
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

func TestBatchSaysWhenAResultDoesNotFit(t *testing.T) {
	page := newBatchPage()
	page.text = strings.Repeat("é", 50000)
	rig := newBatchRig(t, page)
	read := `{"action":"read_page","limit":50000}`
	result, summary := rig.run(t, rig.ctx, read+","+read+","+runScript)
	total := 0
	for _, block := range result.Blocks {
		total += len(block.Text)
	}
	if result.IsError || total > maxBatchResultBytes || !strings.Contains(summary.Steps[1].Note, "did not fit") || summary.Steps[0].Note != "" || summary.Steps[2].Note != "" {
		t.Fatalf("total=%d steps=%+v", total, summary.Steps)
	}
	if !strings.Contains(result.Content, "actions[2] (evaluate) result:") {
		t.Fatal("a later small result was lost")
	}
}
