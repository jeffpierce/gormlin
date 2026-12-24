package browser

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/dom"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// ScriptDOM is the page-script port: arbitrary agent script (evaluate) and the
// native <select> pick (select_option). cefDOM in cmd/gormlin implements it.
// With expected set, neither runs in another document (stale_context).
type ScriptDOM interface {
	Evaluate(ctx context.Context, expected *seam.BrowserReadContext, script string) (dom.Evaluation, error)
	SelectOption(ctx context.Context, expected *seam.BrowserReadContext, selector, optionText, optionValue, matchMode string) (dom.OptionSelection, error)
}

func (f *Family) scriptDOM(action string) (ScriptDOM, error) {
	port, ok := f.DOM.(ScriptDOM)
	if !ok {
		return nil, newError(CodeUnknown, action, "page script port is unavailable", nil)
	}
	return port, nil
}

func (f *Family) evaluate(ctx context.Context, params map[string]any) (tools.ToolResult, error) {
	start := time.Now()
	script, err := requireString(params, "script")
	if err != nil {
		return tools.ToolResult{}, newError(CodeUnknown, "evaluate", err.Error(), nil)
	}
	port, err := f.scriptDOM("evaluate")
	if err != nil {
		return tools.ToolResult{}, err
	}
	evaluation, err := port.Evaluate(ctx, stepDocument(ctx), script)
	if err != nil {
		code := readErrorCode(err)
		slog.WarnContext(ctx, "browser evaluate failed", "module", FamilyModule, "effect", "the tool call returned an error to the agent", "action", "evaluate",
			"script_len", len(script), "read_error_code", code, "cause", err)
		if code == "stale_context" {
			return tools.ToolResult{}, pageReplaced("evaluate")
		}
		return tools.ToolResult{}, newError(CodeUnknown, "evaluate", "script evaluation failed: "+code, err)
	}
	slog.InfoContext(ctx, "browser evaluate observed", "module", FamilyModule, "action", "evaluate", "receipt", true,
		"script_len", len(script), "result_type", evaluation.Type, "result_len", len(evaluation.Value),
		"truncated", evaluation.Truncated, "script_error", evaluation.Error != "", "elapsed_ms", time.Since(start).Milliseconds())
	result, err := tools.JSONResult(evaluation)
	if err != nil {
		return result, err
	}
	result.IsError = evaluation.Error != ""
	return frameToolResult(ctx, NewWebContentSecurity("browser.evaluate"), result)
}

func (f *Family) selectOption(ctx context.Context, params map[string]any) (tools.ToolResult, error) {
	selector, err := requireString(params, "selector")
	if err != nil {
		return tools.ToolResult{}, newError(CodeUnknown, "select_option", err.Error(), nil)
	}
	text, value := stringParam(params, "option_text"), stringParam(params, "option_value")
	if text == "" && value == "" {
		return tools.ToolResult{}, newError(CodeUnknown, "select_option", "option_text or option_value is required", nil)
	}
	mode := stringParam(params, "match_mode")
	if mode == "" {
		mode = "exact"
	}
	if mode != "exact" && mode != "contains" {
		return tools.ToolResult{}, newError(CodeUnknown, "select_option", "match_mode must be exact or contains", nil)
	}
	port, err := f.scriptDOM("select_option")
	if err != nil {
		return tools.ToolResult{}, err
	}
	selection, err := port.SelectOption(ctx, stepDocument(ctx), selector, text, value, mode)
	if err != nil {
		code := readErrorCode(err)
		slog.WarnContext(ctx, "browser select_option failed", "module", FamilyModule, "effect", "the tool call returned an error to the agent", "action", "select_option",
			"selector_len", len(selector), "read_error_code", code, "cause", err)
		if code == "stale_context" {
			return tools.ToolResult{}, pageReplaced("select_option")
		}
		return tools.ToolResult{}, newError(CodeUnknown, "select_option", "select failed: "+code, err)
	}
	slog.InfoContext(ctx, "browser select_option observed", "module", FamilyModule, "action", "select_option", "receipt", true,
		"selector_len", len(selector), "matched", selection.Matched, "verified", selection.Verified, "refused", selection.Error != "")
	if selection.Error != "" {
		return tools.ToolResult{}, newError(CodeTarget, "select_option", selection.Error, nil)
	}
	result, err := tools.JSONResult(selection)
	if err != nil {
		return result, err
	}
	result.IsError = !selection.Verified
	return frameToolResult(ctx, NewWebContentSecurity("browser.select_option"), result)
}
