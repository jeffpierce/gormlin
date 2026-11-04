package browser

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/dom"
	"github.com/jeffpierce/gormlin/internal/browser/wheel"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type ViewportDOM interface {
	ReadViewport(context.Context, *seam.BrowserReadContext) (dom.ViewportRead, error)
}

type PixelWheelHost interface {
	ResolvePixelWheel(context.Context, int32, int32) (wheel.Resolution, error)
}

type scrollResult struct {
	Message                  string            `json:"message"`
	Action                   string            `json:"action"`
	DispatchID               string            `json:"dispatch_id"`
	Outcome                  string            `json:"outcome"`
	Completion               string            `json:"completion"`
	InputPath                string            `json:"input_path"`
	InputDelivery            string            `json:"input_delivery"`
	Direction                string            `json:"direction"`
	Amount                   int32             `json:"amount"`
	X                        float64           `json:"x"`
	Y                        float64           `json:"y"`
	NativeDeltaX             int32             `json:"native_delta_x"`
	NativeDeltaY             int32             `json:"native_delta_y"`
	WheelConversion          wheel.Resolution  `json:"wheel_conversion"`
	Before                   dom.ViewportRead  `json:"before"`
	After                    *dom.ViewportRead `json:"after,omitempty"`
	ReadbackStatus           string            `json:"readback_status"`
	ReadbackErrorCode        string            `json:"readback_error_code,omitempty"`
	ReadbackScope            string            `json:"readback_scope"`
	ReadbackSettle           string            `json:"readback_settle"`
	ReadbackAttempts         int               `json:"readback_attempts"`
	ReadbackWaitMS           int64             `json:"readback_wait_ms"`
	DocumentBoundaryObserved bool              `json:"document_boundary_observed_before"`
	CursorDelta              *cursorDelta      `json:"cursor_delta"`
	ElapsedMS                int64             `json:"elapsed_ms"`
}

// Validate before ownership acquisition as well as at the handler boundary.
// The upper bound is the native wheel API's signed integer range.
func scrollArguments(params map[string]any) (string, int32, error) {
	direction := stringParam(params, "direction")
	switch direction {
	case "up", "down", "left", "right":
	default:
		return "", 0, fmt.Errorf("direction must be up, down, left, or right")
	}
	amount, ok := params["amount"].(float64)
	if !ok || math.IsNaN(amount) || math.IsInf(amount, 0) || amount <= 0 || math.Trunc(amount) != amount || amount > math.MaxInt32 {
		return "", 0, fmt.Errorf("amount must be a positive integer pixel count within the native signed 32-bit range")
	}
	return direction, int32(amount), nil
}

func (f *Family) scroll(ctx context.Context, params map[string]any) (tools.ToolResult, error) {
	started := time.Now()
	direction, amount, err := scrollArguments(params)
	if err != nil {
		return tools.ToolResult{}, newError(CodeUnknown, "scroll", err.Error(), err)
	}
	expected, err := expectedReadContext(params)
	if err != nil {
		return tools.ToolResult{}, newError(CodeUnknown, "scroll", err.Error(), err)
	}
	reader, ok := f.DOM.(ViewportDOM)
	if !ok {
		return tools.ToolResult{}, newError(CodeTarget, "scroll", "qualified viewport reader is unavailable", nil)
	}
	before, err := reader.ReadViewport(ctx, expected)
	if err != nil {
		return tools.ToolResult{}, newError(CodeTarget, "scroll", "viewport measurement failed: "+readErrorCode(err), err)
	}
	if !before.Context.Valid() || before.ObservedAt == "" || before.Width <= 0 || before.Height <= 0 || before.Width > math.MaxInt32 || before.Height > math.MaxInt32 {
		return tools.ToolResult{}, newError(CodeTarget, "scroll", "viewport has no valid native input point", nil)
	}
	x, y := math.Floor(before.Width/2), math.Floor(before.Height/2)
	dx, dy := nativeWheelDeltas(direction, amount)
	resolver, ok := f.Host.(PixelWheelHost)
	if !ok {
		return tools.ToolResult{}, newError("ERR-BROWSER-WHEEL-UNAVAILABLE", "scroll", "pixel wheel resolver is unavailable", nil)
	}
	conversion, err := resolver.ResolvePixelWheel(ctx, dx, dy)
	if err != nil {
		code := "ERR-BROWSER-WHEEL-UNAVAILABLE"
		var conversionError *wheel.Error
		if errors.As(err, &conversionError) {
			code = conversionError.Code
		}
		execution := tools.ExecutionContextFrom(ctx)
		slog.InfoContext(ctx, "browser wheel conversion failed", "module", FamilyModule, "receipt", true,
			"operation_id", execution.OperationID, "tool_call_id", execution.ToolCallID,
			"config_revision", execution.ConfigRevision, "action", "scroll", "direction", direction,
			"amount", amount, "error_code", code, "cause", err, "effect_started", false)
		return tools.ToolResult{}, newError(code, "scroll", err.Error(), err)
	}
	dx, dy = conversion.X.NativeUnits, conversion.Y.NativeUnits
	atBoundary := documentAtBoundary(before, direction)
	dispatchCtx, dispatchID := withInputDispatch(ctx, "scroll",
		slog.String("direction", direction), slog.Int64("amount", int64(amount)),
		slog.Float64("before_width", before.Width), slog.Float64("before_height", before.Height),
		slog.Float64("before_scroll_x", before.ScrollX), slog.Float64("before_scroll_y", before.ScrollY),
		slog.Float64("before_max_scroll_x", before.MaxScrollX), slog.Float64("before_max_scroll_y", before.MaxScrollY),
		slog.Int64("browser_id", before.Context.BrowserID), slog.Bool("document_boundary_observed_before", atBoundary))
	delta, measured, injectErr := measureCursorDelta(func() error {
		return f.Host.MouseWheel(dispatchCtx, x, y, float64(dx), float64(dy))
	})
	if !measured {
		slog.DebugContext(ctx, "browser cursor measurement failed", "module", FamilyModule, "effect", "no visual cursor was drawn; the action itself proceeded", "action", "scroll")
	}
	if injectErr != nil {
		// A named native refusal (macOS wheel) means nothing was dispatched and
		// no DOM/JS fallback ran (trust contract G1/G2); say which one.
		var named interface{ RefusalCode() string }
		if errors.As(injectErr, &named) {
			if named.RefusalCode() == "tab_hidden" {
				return tools.ToolResult{}, newError(CodeInputRefused, "scroll",
					"Tab is not on screen. Chromium drops input to hidden tabs. Show or focus this tab in the browser UI first, then retry.", injectErr)
			}
			return tools.ToolResult{}, newError(CodeInputRefused, "scroll",
				"native wheel refused ("+named.RefusalCode()+"): nothing was scrolled and no script fallback was used", injectErr)
		}
		return tools.ToolResult{}, newError(CodeUnknown, "scroll", "host-injected wheel failed", injectErr)
	}
	result := scrollResult{
		Action: "scroll", DispatchID: dispatchID, Outcome: "issued", Completion: "not_confirmed", InputPath: "host-injected",
		InputDelivery: "not_context_fenced", Direction: direction, Amount: amount, X: x, Y: y,
		NativeDeltaX: dx, NativeDeltaY: dy, WheelConversion: conversion, Before: before, CursorDelta: delta,
		ReadbackScope: "document_and_nearest_target_scroller", DocumentBoundaryObserved: atBoundary,
	}
	settle := settleScrollReadback(ctx, reader, before)
	result.ReadbackSettle, result.ReadbackAttempts, result.ReadbackWaitMS = settle.Outcome, settle.Attempts, settle.Wait.Milliseconds()
	if settle.Err != nil {
		result.ReadbackStatus, result.ReadbackErrorCode = "unavailable", readErrorCode(settle.Err)
	} else if settle.Outcome == settleCancelled {
		result.ReadbackStatus, result.ReadbackErrorCode = "unavailable", "cancelled"
	} else {
		result.After = settle.After
		result.ReadbackStatus = "observed_unchanged"
		if settle.Outcome == settleChanged {
			result.ReadbackStatus = "observed_changed"
		}
	}
	decision, cause := "effect_unconfirmed", "readback_unavailable"
	if settle.Err == nil && settle.Outcome == settleDeadline {
		result.Outcome, result.Completion = "scroll_no_effect", "no_effect"
		result.Message = noScrollEffectMessage(direction, before)
		decision, cause = "no_effect", "scroll_no_effect"
	} else if settle.Err == nil && settle.Outcome == settleChanged && settle.After != nil {
		result.Outcome, result.Completion = "issued", "confirmed"
		result.Message = observedScrollMessage(direction, amount, before, *settle.After)
		decision, cause = "effect_observed", "scroll_offset_changed"
	} else if settle.Outcome == settleCancelled {
		result.Message = fmt.Sprintf("Scroll issued %s %dpx; effect could not be confirmed because readback was cancelled", direction, amount)
		cause = "readback_cancelled"
	} else {
		result.Message = fmt.Sprintf("Scroll issued %s %dpx; effect could not be confirmed because readback failed (%s)", direction, amount, result.ReadbackErrorCode)
	}
	result.ElapsedMS = time.Since(started).Milliseconds()
	execution := tools.ExecutionContextFrom(ctx)
	slog.InfoContext(ctx, "browser.scroll.result", "module", FamilyModule, "receipt", true,
		"operation_id", execution.OperationID, "tool_call_id", execution.ToolCallID, "dispatch_id", dispatchID,
		"config_revision", execution.ConfigRevision, "action", "scroll", "decision", decision, "cause", cause,
		"direction", direction, "amount", amount, "outcome", result.Outcome,
		"input_path", result.InputPath, "input_delivery", result.InputDelivery, "completion", result.Completion,
		"x", x, "y", y, "native_delta_x", dx, "native_delta_y", dy,
		"wheel_conversion", conversion,
		"browser_id", before.Context.BrowserID, "frame_id", before.Context.FrameID,
		"renderer_id", before.Context.RendererID, "context_id", before.Context.ContextID,
		"readback_status", result.ReadbackStatus, "readback_error_code", result.ReadbackErrorCode,
		"readback_scope", result.ReadbackScope, "readback_settle", result.ReadbackSettle,
		"readback_attempts", result.ReadbackAttempts, "readback_wait_ms", result.ReadbackWaitMS,
		"document_boundary_observed_before", result.DocumentBoundaryObserved, "message", result.Message,
		"cursor_delta", *delta)
	encoded, err := tools.JSONResult(result)
	if err != nil {
		return tools.ToolResult{}, err
	}
	return frameToolResult(ctx, NewWebContentSecurity("browser.scroll"), encoded)
}

// Native CEF wheel offsets are content-motion deltas, opposite the requested
// document scroll direction. Chromium constructs DOM deltaX/deltaY by negating
// these native offsets; no CDP or DOM scrolling is used for this action.
func nativeWheelDeltas(direction string, amount int32) (dx, dy int32) {
	switch direction {
	case "up":
		dy = amount
	case "down":
		dy = -amount
	case "left":
		dx = amount
	case "right":
		dx = -amount
	}
	return
}

func documentAtBoundary(view dom.ViewportRead, direction string) bool {
	switch direction {
	case "up":
		return view.ScrollY <= 0
	case "down":
		return view.ScrollY >= view.MaxScrollY
	case "left":
		return view.ScrollX <= view.MinScrollX
	case "right":
		return view.ScrollX >= view.MaxScrollX
	}
	return false
}
