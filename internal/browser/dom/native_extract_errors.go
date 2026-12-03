package dom

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

// Typed extraction refusals. ExtractError carries the measurement, never page
// text, so it may be logged and shown to the model.
const (
	ExtractSizeLimit           = "size_limit"
	ExtractTimeBudget          = "time_budget"
	ExtractSelectorNoMatch     = "selector_no_match"
	ExtractSelectorInvalid     = "selector_invalid"
	ExtractSelectorUnsupported = "selector_unsupported"
	// ExtractTransferLost: the page no longer holds the walk result (expired,
	// or the page dropped it) before the host pulled every chunk.
	ExtractTransferLost = "transfer_lost"
	// ExtractTransferCorrupt: the reassembled chunks do not match the length
	// or hash the walk reported.
	ExtractTransferCorrupt = "transfer_corrupt"
)

type ExtractError struct {
	Code  string
	Kind  string
	Stage string // where the page script stopped: select, text, elements, header, store, transfer
	// MeasuredBytes is the UTF-8 content size the walk counted. With
	// MeasuredComplete false the walk ran out of time first, so the real size
	// is at least this.
	MeasuredBytes    int64
	MeasuredComplete bool
	CapBytes         int
	BudgetMS         int64
	VisitedNodes     int
	DocumentElements int
	WalkMS           int64
	MatchCount       int
	cause            error
}

func (e *ExtractError) Error() string {
	switch e.Code {
	case ExtractSizeLimit:
		qualifier := ""
		if !e.MeasuredComplete {
			qualifier = "at least "
		}
		return fmt.Sprintf("browser extraction refused: size_limit: content measured %s%d bytes, cap %d bytes; "+
			"pass a selector to read one container", qualifier, e.MeasuredBytes, e.CapBytes)
	case ExtractTimeBudget:
		return fmt.Sprintf("browser extraction refused: time_budget: walk stopped after %d ms (budget %d ms) at %d visited nodes "+
			"of a %d-element document, %d bytes so far; pass a selector to read one container",
			e.WalkMS, e.BudgetMS, e.VisitedNodes, e.DocumentElements, e.MeasuredBytes)
	case ExtractSelectorNoMatch:
		return "browser extraction refused: selector_no_match: the selector matched no element"
	case ExtractSelectorInvalid:
		return "browser extraction refused: selector_invalid: the selector is empty, longer than 1024 bytes, or not valid CSS"
	case ExtractSelectorUnsupported:
		return "browser extraction refused: selector_unsupported: the accessibility tree is read whole by Chromium; it cannot be scoped to a selector"
	}
	return "browser extraction failed: " + e.Code
}

func (e *ExtractError) Unwrap() error         { return e.cause }
func (e *ExtractError) ReadErrorCode() string { return e.Code }

// logExtractRefusal applies Jeff's levels: an over-size or over-time page is
// about to break a read (WARN); no match is an ordinary outcome (INFO); a
// cancel or the caller's own deadline is DEBUG here because every caller owns
// the one INFO for it (the browser tool's "browser read cancelled" / "browser
// read stopped by its caller", web_fetch's "web_fetch finished" refused);
// anything else broke (ERROR, with cause and stage).
func logExtractRefusal(ctx context.Context, kind string, selector string, err error, started time.Time) {
	attrs := []any{"module", "browser", "kind", kind, "selector", selectorForLog(selector), "elapsed_ms", time.Since(started).Milliseconds()}
	extract, ok := err.(*ExtractError)
	if !ok {
		code := "evaluation_failed"
		if coded, ok := err.(interface{ ReadErrorCode() string }); ok {
			code = coded.ReadErrorCode()
		}
		attrs = append(attrs, "code", code, "stage", "bridge", "cause", err.Error())
		if code == "cancelled" || errors.Is(err, context.Canceled) {
			// The caller stopped the read: nothing broke (jeff:215, the gormlin_bugs:547 class);
			// the tool layer logs the one INFO, this is the detail.
			slog.DebugContext(ctx, "browser extraction cancelled", attrs...)
			return
		}
		if code == "timeout" && ctx.Err() != nil {
			// The caller's own context ended the wait, not the read's budget:
			// the page and the browser did not fail (jeff:215). The tool layer logs the
			// one INFO ("browser read stopped by its caller"); this is the detail.
			stoppedBy := "caller_deadline_exceeded"
			if errors.Is(ctx.Err(), context.Canceled) {
				stoppedBy = "caller_cancelled"
			}
			slog.DebugContext(ctx, "browser extraction stopped by its caller", append(attrs, "stopped_by", stoppedBy)...)
			return
		}
		if code == "timeout" {
			// The renderer did not answer within the native read deadline while
			// the caller still had time: an over-time page (WARN); the tool layer
			// refuses it as time_budget.
			slog.WarnContext(ctx, "browser extraction refused", attrs...)
			return
		}
		slog.ErrorContext(ctx, "browser extraction failed", attrs...)
		return
	}
	attrs = append(attrs, "code", extract.Code, "stage", extract.Stage, "measured_bytes", extract.MeasuredBytes,
		"measured_complete", extract.MeasuredComplete, "cap_bytes", extract.CapBytes, "budget_ms", extract.BudgetMS,
		"visited_nodes", extract.VisitedNodes, "document_elements", extract.DocumentElements,
		"walk_ms", extract.WalkMS, "match_count", extract.MatchCount)
	switch extract.Code {
	case ExtractSizeLimit, ExtractTimeBudget:
		slog.WarnContext(ctx, "browser extraction refused", attrs...)
	case ExtractSelectorNoMatch, ExtractSelectorInvalid, ExtractSelectorUnsupported:
		slog.InfoContext(ctx, "browser extraction refused", attrs...)
	default:
		if extract.cause != nil {
			attrs = append(attrs, "cause", extract.cause.Error())
		}
		if errors.Is(extract.cause, context.Canceled) {
			slog.DebugContext(ctx, "browser extraction cancelled", attrs...)
			return
		}
		slog.ErrorContext(ctx, "browser extraction failed", attrs...)
	}
}

// selectorForLog keeps the model-supplied selector (tool input, not page
// content) bounded in the log.
func selectorForLog(selector string) string {
	clipped, _ := clip(selector, 200)
	return clipped
}
