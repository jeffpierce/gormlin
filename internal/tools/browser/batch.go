package browser

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// batch runs the steps in order on the document the tab shows now. Each step
// goes back through the registry (ExecutionContext.RunNested) and so through
// Dispatch, with every check its single call gets; nothing is checked here in
// a step's stead.
func (f *Family) batch(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
	run := &batchRun{callID: call.ID, started: time.Now(), stoppedAt: -1}
	calls, err := parseBatch(call.Arguments)
	if err != nil {
		run.log(ctx, "invalid_arguments", seam.EffectNone)
		return tools.ToolResult{}, err
	}
	run.calls = calls
	execution := tools.ExecutionContextFrom(ctx)
	var document seam.BrowserReadContext
	left := false // a step went to another page, or answered a dialog that kept this one from being named
	tools.SetStopResult(ctx, run.stopped)
	for index, step := range calls {
		if ctx.Err() != nil {
			break
		}
		run.begin(index)
		if !left && !document.Valid() && actsOnPage(step.action) {
			document, _ = f.shownContext(ctx, step.action) // without a name, Dispatch refuses a step that acts
		}
		stepCtx := withBatchStep(ctx, batchStep{document: document, actsLater: actsAfter(calls, index)})
		stepCall := tools.ToolCall{ID: call.ID, IDSource: call.IDSource, Name: FamilyName, Arguments: step.raw, Index: call.Index}
		active := f.activeTabID()
		var result tools.ToolResult
		if step.action == "webmcp_call" { // its handler knows no batch
			err = f.confirmStepDocument(stepCtx, step.action)
		}
		if err == nil {
			result, err = execution.RunNested(stepCtx, stepCall)
		}
		if err != nil {
			result = tools.StoppedResult(call.ID, err)
		}
		if run.finish(stepCall, result) {
			break
		}
		// A close can finish later, so closing the active tab counts at once.
		closedActive := step.action == "close_tab" && (step.tabID == active || f.activeTabID() != active)
		if leavesPage(step.action) || closedActive || step.action == "handle_dialog" && !document.Valid() {
			left, document = true, seam.BrowserReadContext{}
		}
	}
	if ctx.Err() != nil && run.unfinished() {
		run.log(ctx, "stopped", seam.EffectUnknown)
		return run.stopped(ctx.Err()), nil
	}
	result, err := run.result()
	if err != nil {
		return tools.ToolResult{}, err
	}
	result = f.fitBatch(ctx, result)
	cause := "all_steps_done"
	if run.stoppedAt >= 0 {
		cause = run.steps[run.stoppedAt].Cause
	}
	run.log(ctx, cause, run.effect)
	return result, nil
}

// actsOnPage is false for a step that does not depend on which page is shown.
func actsOnPage(action string) bool {
	switch action {
	case "navigate", "new_tab", "home", "stop", "list_tabs", "switch_tab", "close_tab", "handle_dialog", "fetch_page", "webmcp_sites":
		return false
	}
	return true
}

// activeTabID is "" where no tab strip is wired.
func (f *Family) activeTabID() string {
	if f.ListTabs == nil {
		return ""
	}
	return f.ListTabs().ActiveTabID
}

func leavesPage(action string) bool {
	switch action {
	case "navigate", "new_tab", "home", "switch_tab", "back", "forward", "reload":
		return true
	}
	return false
}

func actsAfter(calls []batchCall, index int) bool {
	for _, later := range calls[index+1:] {
		if mutatingAction(later.action) {
			return true
		}
	}
	return false
}

// log writes the batch's one receipt; each step wrote its own.
func (r *batchRun) log(ctx context.Context, cause string, effect seam.EffectState) {
	r.mu.Lock()
	defer r.mu.Unlock()
	execution := tools.ExecutionContextFrom(ctx)
	attrs := []any{"module", FamilyModule, "receipt", true, "operation_id", execution.OperationID, "tool_call_id", r.callID,
		"steps_requested", len(r.calls), "steps_run", r.ran, "steps_done", r.done, "cause", cause,
		"effect", string(effect), "elapsed_ms", time.Since(r.started).Milliseconds()}
	if r.done < len(r.calls) { // steps are done in order, so this is the one it stopped at
		attrs = append(attrs, "stopped_at", r.done, "stopped_action", r.calls[r.done].action)
	}
	slog.InfoContext(ctx, "browser batch", attrs...)
}

// stopped is the answer when the call is stopped under the batch: at once,
// from what has been recorded, without waiting for the step under way.
func (r *batchRun) stopped(cause error) tools.ToolResult {
	r.mu.Lock()
	defer r.mu.Unlock()
	text := fmt.Sprintf("the batch was stopped. It did %d of %d steps on the page, and what they did stays done.", r.done, len(r.calls))
	if r.ran > r.done {
		state := "was under way and may have acted"
		if len(r.steps) == r.ran && r.steps[r.ran-1].Effect == "" {
			state = "had not acted"
		}
		text += fmt.Sprintf(" %s %s.", stepName(r.ran-1, r.calls[r.ran-1].action), state)
	}
	return tools.StoppedResult(r.callID, fmt.Errorf("%s Later steps were not run: %w", text, cause))
}
