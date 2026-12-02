package browser

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/tools"
)

// AccessibilityReadBudget bounds the whole read_accessibility_tree read (page
// metadata, Chromium's computed tree, page metadata again); cmd/gormlin
// applies it around the native reads.
const AccessibilityReadBudget = 5 * time.Second

// nativeReadBudget is the per-evaluation deadline of a native page read
// (internal/browser/cef/read_context.go readDeadline): the walk and each
// chunk pull of read_page.
const nativeReadBudget = 5 * time.Second

// ReadStageError names how far a multi-step native read got when it failed.
type ReadStageError struct {
	Stage string
	Err   error
}

func (e *ReadStageError) Error() string { return e.Stage + ": " + e.Err.Error() }
func (e *ReadStageError) Unwrap() error { return e.Err }

func readStage(err error) string {
	var staged *ReadStageError
	if errors.As(err, &staged) {
		return staged.Stage
	}
	return "unknown"
}

// timeBudgetRefusal is the decision for a read that ran out of its native
// deadline: an over-time page, not a broken read. It is refused as
// ERR-BROWSER-TIME-BUDGET with a next step that can work (a scoped read_page),
// because reading the same page again runs into the same deadline. The tree
// read WARNs here; a read_page walk was already WARNed by dom.
func timeBudgetRefusal(ctx context.Context, action, kind, stage string, err error) *Error {
	execution := tools.ExecutionContextFrom(ctx)
	budget, what := nativeReadBudget, "the page did not answer a native read"
	hint := "pass a selector to read one container of the page (read_page format text or elements)"
	if action == accessibilityKind {
		budget, what = AccessibilityReadBudget, "Chromium's computed accessibility tree was not read"
		hint = "this page's tree is too slow to read whole; use read_page (format text or elements) with a selector instead"
	}
	attrs := []any{"module", FamilyModule, "action", action, "kind", kind, "code", "time_budget",
		"stage", stage, "read_stage", readStage(err), "budget_ms", budget.Milliseconds(), "measured_bytes", "unknown",
		"operation_id", execution.OperationID, "tool_call_id", execution.ToolCallID}
	if action == accessibilityKind {
		slog.WarnContext(ctx, "browser read refused: over the native read time budget", attrs...)
	} else {
		slog.DebugContext(ctx, "browser read refusal correlated", attrs...)
	}
	where := ""
	if s := readStage(err); s != "unknown" {
		where = "stopped at " + s + "; "
	}
	return newError(CodeTimeBudget, action, fmt.Sprintf("time_budget: %s within the %d ms budget (%ssize unknown); %s",
		what, budget.Milliseconds(), where, hint), err)
}
