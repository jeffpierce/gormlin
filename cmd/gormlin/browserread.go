package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/browser/dom"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

// nativeRead carries only host-owned correlation/context through CEF IPC.
// Page console output is never a reply channel for production browser reads.
func (a *cefBrowserHost) nativeRead(ctx context.Context, expected *seam.BrowserReadContext, expression string) (string, seam.BrowserReadContext, error) {
	started := time.Now()
	provenance := tools.ExecutionContextFrom(ctx)
	handle := a.currentHandle(ctx)
	if err := a.secureGuard(ctx, "browser.read", handle); err != nil {
		return "", seam.BrowserReadContext{}, err
	}
	result, err := a.host.ReadContextEval(ctx, handle, expected, expression)
	code, requestID := "observed", result.RequestID
	if err != nil {
		code = "read_failed"
		var nativeError *cef.ReadError
		if errors.As(err, &nativeError) {
			code, requestID = nativeError.Code, nativeError.RequestID
		}
	}
	slog.InfoContext(ctx, "browser native read settled", "module", "browser", "receipt", true,
		"operation_id", provenance.OperationID, "tool_call_id", provenance.ToolCallID,
		"config_revision", provenance.ConfigRevision, "request_id", requestID,
		"handle", handle,
		"expected_context", expected != nil, "outcome", code,
		"browser_id", result.Context.BrowserID, "frame_id", result.Context.FrameID,
		"renderer_id", result.Context.RendererID, "context_id", result.Context.ContextID,
		"result_bytes", len(result.Value), "elapsed_ms", time.Since(started).Milliseconds())
	if err != nil {
		return "", seam.BrowserReadContext{}, err
	}
	return result.Value, result.Context, nil
}

// Eval is retained for the existing BrowserHost port. Callers needing identity
// use the qualified DOM port below. This expression is measurement only.
func (a *cefBrowserHost) Eval(ctx context.Context, expression string) (string, error) {
	value, _, err := a.nativeRead(ctx, nil,
		`(function(){var value=(`+expression+`);return value==null?"":String(value);})()`)
	return value, err
}

type cefDOM struct {
	hostAdapter *cefBrowserHost
	// wiring receives the source-read observation. It is optional: a nil wiring
	// reads exactly the same page and only publishes no progress.
	wiring *browserWiring
}

func (d cefDOM) ReadPage(ctx context.Context, format string, expected *seam.BrowserReadContext) (dom.PageRead, error) {
	page, err := dom.NativeReadPage(ctx, d.hostAdapter.nativeRead, format, expected)
	if err == nil && d.wiring != nil {
		d.wiring.observeSourceRead(ctx, page.URL)
	}
	return page, err
}

// Snapshot and Text satisfy the older measurement interface. Production
// read_page consumes ReadPage so these projections cannot discard provenance.
func (d cefDOM) Snapshot(ctx context.Context) ([]browsertools.SnapshotElement, error) {
	page, err := d.ReadPage(ctx, "elements", nil)
	if err != nil {
		return nil, err
	}
	return snapshotElements(page), nil
}

func snapshotElements(page dom.PageRead) []browsertools.SnapshotElement {
	out := make([]browsertools.SnapshotElement, len(page.Elements))
	for i, el := range page.Elements {
		out[i] = browsertools.SnapshotElement{
			Tag: el.Tag, Role: el.Role, Text: el.Text, Href: el.Href, Selector: el.Selector,
			X: float64(el.X), Y: float64(el.Y), Width: float64(el.Width), Height: float64(el.Height),
			Visible: el.Visible, Value: el.Value, ValueTruncated: el.ValueTruncated,
			ValueWithheld: el.ValueWithheld, Checked: el.Checked,
		}
	}
	return out
}

func (d cefDOM) Text(ctx context.Context) (string, error) {
	page, err := d.ReadPage(ctx, "text", nil)
	return page.Text, err
}

func (d cefDOM) ResolveTarget(ctx context.Context, selector string) (browsertools.Target, error) {
	return resolveTarget(ctx, d.hostAdapter.nativeRead, selector)
}

// resolveTarget measures selector through read, the surface's native evaluator.
func resolveTarget(ctx context.Context, read dom.NativeEvaluator, selector string) (browsertools.Target, error) {
	target, err := dom.NativeResolveTarget(ctx, read, selector)
	if err != nil {
		return browsertools.Target{}, err
	}
	return browsertools.Target{
		Rect: browsertools.Rect{X: float64(target.Rect.X), Y: float64(target.Rect.Y),
			Width: float64(target.Rect.Width), Height: float64(target.Rect.Height)},
		Hazard: target.Hazard, Reason: target.Reason,
		Context: target.Context, URL: target.URL, Title: target.Title, ObservedAt: target.ObservedAt,
	}, nil
}

// ReadTargetValue refuses to measure a successor V8 context. It verifies only
// this readback's context; CEF host-input delivery itself remains unfenced.
func (d cefDOM) ReadTargetValue(ctx context.Context, target browsertools.Target, selector string) (browsertools.TargetReadback, error) {
	return readTargetValue(ctx, d.hostAdapter.nativeRead, target, selector)
}

func readTargetValue(ctx context.Context, read dom.NativeEvaluator, target browsertools.Target, selector string) (browsertools.TargetReadback, error) {
	if !target.Context.Valid() {
		return browsertools.TargetReadback{}, &cef.ReadError{Code: "invalid_request"}
	}
	quoted, _ := json.Marshal(selector)
	expression := `(function(){var el=document.querySelector(` + string(quoted) + `);
if(!el)return JSON.stringify({error:"target_missing"});
var value=String(el.value==null?"":el.value);
return JSON.stringify({value:value.slice(0,20000),truncated:value.length>20000,
url:String(location.href).slice(0,4096),title:String(document.title).slice(0,512)});})()`
	value, executionContext, err := read(ctx, &target.Context, expression)
	if err != nil {
		return browsertools.TargetReadback{}, err
	}
	var result struct {
		Value     string `json:"value"`
		URL       string `json:"url"`
		Title     string `json:"title"`
		Truncated bool   `json:"truncated"`
		Error     string `json:"error"`
	}
	if err := json.Unmarshal([]byte(value), &result); err != nil {
		return browsertools.TargetReadback{}, fmt.Errorf("browser target readback: invalid payload")
	}
	if result.Error != "" {
		return browsertools.TargetReadback{}, &cef.ReadError{Code: "unavailable"}
	}
	clipField := func(value string, limit int) string {
		runes := []rune(value)
		if len(runes) > limit {
			result.Truncated = true
			return string(runes[:limit])
		}
		return value
	}
	result.Value = clipField(result.Value, 20000)
	result.URL = clipField(result.URL, 4096)
	result.Title = clipField(result.Title, 512)
	return browsertools.TargetReadback{Context: executionContext, URL: result.URL, Title: result.Title,
		Value: result.Value, Truncated: result.Truncated, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano)}, nil
}

// Evaluate and SelectOption are the agent page-script port (browser tool
// evaluate / select_option). They run in the active tab's main frame.
func (d cefDOM) Evaluate(ctx context.Context, script string) (dom.Evaluation, error) {
	return dom.NativeEvaluate(ctx, d.hostAdapter.nativeRead, script)
}

func (d cefDOM) SelectOption(ctx context.Context, selector, optionText, optionValue, matchMode string) (dom.OptionSelection, error) {
	return dom.NativeSelectOption(ctx, d.hostAdapter.nativeRead, selector, optionText, optionValue, matchMode)
}
